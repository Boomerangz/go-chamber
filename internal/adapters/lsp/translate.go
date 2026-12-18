package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"
)

const (
	maxRenderedLocations = 100
	maxRenderedChars     = 16000
)

type serverCapabilities struct {
	positionEncoding string
	openClose        bool
	definition       bool
	references       bool
	implementation   bool
	hover            bool
}

func parseInitializeResult(raw json.RawMessage) (serverCapabilities, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return serverCapabilities{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "initialize result must be an object"}
	}
	capRaw, ok := top["capabilities"]
	if !ok {
		return serverCapabilities{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "initialize result missing capabilities"}
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(capRaw, &caps); err != nil || caps == nil {
		return serverCapabilities{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "initialize capabilities must be an object"}
	}
	var out serverCapabilities
	if encRaw, ok := caps["positionEncoding"]; ok && string(bytes.TrimSpace(encRaw)) != "null" {
		var enc string
		if err := json.Unmarshal(encRaw, &enc); err != nil {
			return serverCapabilities{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid positionEncoding capability"}
		}
		out.positionEncoding = enc
		if enc != "utf-16" {
			return serverCapabilities{}, &app.LspError{Code: app.LspErrUnsupportedEncoding, Message: fmt.Sprintf("unsupported positionEncoding %q (only utf-16 supported)", enc)}
		}
	}
	out.openClose = supportsOpenClose(caps["textDocumentSync"])
	out.definition = capabilityEnabled(caps["definitionProvider"])
	out.references = capabilityEnabled(caps["referencesProvider"])
	out.implementation = capabilityEnabled(caps["implementationProvider"])
	out.hover = capabilityEnabled(caps["hoverProvider"])
	return out, nil
}

func capabilityEnabled(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" || string(trimmed) == "false" {
		return false
	}
	if string(trimmed) == "true" {
		return true
	}
	return trimmed[0] == '{'
}

func supportsOpenClose(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return false
	}
	var n int
	if err := json.Unmarshal(trimmed, &n); err == nil {
		return n == 1 || n == 2
	}
	var obj struct {
		OpenClose bool `json:"openClose"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		return obj.OpenClose
	}
	return false
}

func (c serverCapabilities) supports(op app.LspOperation) bool {
	if !c.openClose {
		return false
	}
	switch op {
	case app.LspGoToDefinition:
		return c.definition
	case app.LspFindReferences:
		return c.references
	case app.LspGoToImplementation:
		return c.implementation
	case app.LspHover:
		return c.hover
	default:
		return false
	}
}

func finalExtension(filePath string) string {
	s := strings.ReplaceAll(filePath, "\\", "/")
	base := path.Base(s)
	if base == "." || base == "/" || base == "" {
		return ""
	}
	idx := strings.LastIndexByte(base, '.')
	if idx <= 0 || idx == len(base)-1 {
		return ""
	}
	return strings.ToLower(base[idx:])
}

func pathToFileURI(absPath string) string {
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	return u.String()
}

func fileURIToPath(rawURI string) (string, bool) {
	u, err := url.Parse(rawURI)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	return filepath.Clean(filepath.FromSlash(u.Path)), true
}

func displayURI(rawURI, workspaceURI string) string {
	targetPath, ok := fileURIToPath(rawURI)
	if !ok {
		return rawURI
	}
	if wsPath, wsOK := fileURIToPath(workspaceURI); wsOK {
		if rel, err := filepath.Rel(wsPath, targetPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(targetPath)
}

func parseRange(raw json.RawMessage) (app.LspRange, error) {
	var r struct {
		Start *struct {
			Line      *int `json:"line"`
			Character *int `json:"character"`
		} `json:"start"`
		End *struct {
			Line      *int `json:"line"`
			Character *int `json:"character"`
		} `json:"end"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Start == nil || r.End == nil ||
		r.Start.Line == nil || r.Start.Character == nil || r.End.Line == nil || r.End.Character == nil {
		return app.LspRange{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid LSP range"}
	}
	if *r.Start.Line < 0 || *r.Start.Character < 0 || *r.End.Line < 0 || *r.End.Character < 0 {
		return app.LspRange{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "negative LSP coordinates"}
	}
	return app.LspRange{
		Start: app.LspPosition{Line: *r.Start.Line, Character: *r.Start.Character},
		End:   app.LspPosition{Line: *r.End.Line, Character: *r.End.Character},
	}, nil
}

func parseOneLocation(raw json.RawMessage) (app.LspLocation, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return app.LspLocation{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "location entry must be an object"}
	}
	if targetRaw, isLink := obj["targetUri"]; isLink {
		var uri string
		if err := json.Unmarshal(targetRaw, &uri); err != nil || uri == "" {
			return app.LspLocation{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid LocationLink targetUri"}
		}
		rngRaw := obj["targetSelectionRange"]
		if len(rngRaw) == 0 {
			rngRaw = obj["targetRange"]
		}
		rng, err := parseRange(rngRaw)
		if err != nil {
			return app.LspLocation{}, err
		}
		return app.LspLocation{URI: uri, Range: rng}, nil
	}
	uriRaw, hasURI := obj["uri"]
	rngRaw, hasRng := obj["range"]
	if !hasURI || !hasRng {
		return app.LspLocation{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "location missing uri or range"}
	}
	var uri string
	if err := json.Unmarshal(uriRaw, &uri); err != nil || uri == "" {
		return app.LspLocation{}, &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid location uri"}
	}
	rng, err := parseRange(rngRaw)
	if err != nil {
		return app.LspLocation{}, err
	}
	return app.LspLocation{URI: uri, Range: rng}, nil
}

func parseLocationsResult(raw json.RawMessage) ([]app.LspLocation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return []app.LspLocation{}, nil
	}
	if trimmed[0] == '{' {
		loc, err := parseOneLocation(trimmed)
		if err != nil {
			return nil, err
		}
		return []app.LspLocation{loc}, nil
	}
	if trimmed[0] == '[' {
		var entries []json.RawMessage
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, &app.LspError{Code: app.LspErrMalformedResponse, Message: "malformed locations array"}
		}
		out := make([]app.LspLocation, 0, len(entries))
		for _, entry := range entries {
			loc, err := parseOneLocation(entry)
			if err != nil {
				return nil, err
			}
			out = append(out, loc)
		}
		return out, nil
	}
	return nil, &app.LspError{Code: app.LspErrMalformedResponse, Message: "unexpected locations response type"}
}

func parseMarkedString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", &app.LspError{Code: app.LspErrMalformedResponse, Message: "empty hover item"}
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid hover string"}
		}
		return s, nil
	}
	if trimmed[0] == '{' {
		var obj struct {
			Kind     string  `json:"kind"`
			Language string  `json:"language"`
			Value    *string `json:"value"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil || obj.Value == nil {
			return "", &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid hover object"}
		}
		if obj.Language != "" {
			return "```" + obj.Language + "\n" + *obj.Value + "\n```", nil
		}
		return *obj.Value, nil
	}
	return "", &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid hover contents item"}
}

func parseHoverResult(raw json.RawMessage) (*app.LspHoverResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, &app.LspError{Code: app.LspErrMalformedResponse, Message: "hover result must be an object"}
	}
	contentsRaw, ok := obj["contents"]
	if !ok {
		return nil, &app.LspError{Code: app.LspErrMalformedResponse, Message: "hover result missing contents"}
	}
	cTrim := bytes.TrimSpace(contentsRaw)
	var text string
	if len(cTrim) > 0 && cTrim[0] == '[' {
		var parts []json.RawMessage
		if err := json.Unmarshal(cTrim, &parts); err != nil {
			return nil, &app.LspError{Code: app.LspErrMalformedResponse, Message: "invalid hover contents array"}
		}
		chunks := make([]string, 0, len(parts))
		for _, p := range parts {
			s, err := parseMarkedString(p)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(s) != "" {
				chunks = append(chunks, s)
			}
		}
		text = strings.Join(chunks, "\n\n")
	} else {
		var err error
		text, err = parseMarkedString(cTrim)
		if err != nil {
			return nil, err
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	hover := &app.LspHoverResult{Contents: text}
	if rngRaw, hasRng := obj["range"]; hasRng && string(bytes.TrimSpace(rngRaw)) != "null" {
		rng, err := parseRange(rngRaw)
		if err != nil {
			return nil, err
		}
		hover.Range = &rng
	}
	return hover, nil
}

func truncateRunesWithMarker(s string, maxChars int, marker string) string {
	if utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	budget := maxChars - utf8.RuneCountInString(marker)
	if budget < 0 {
		budget = 0
	}
	runes := []rune(s)
	return string(runes[:budget]) + marker
}

func formatLspResult(res app.LspResult) string {
	switch res.Kind {
	case app.LspResultHover:
		if res.Hover == nil || strings.TrimSpace(res.Hover.Contents) == "" {
			return "No hover information."
		}
		return truncateRunesWithMarker(res.Hover.Contents, maxRenderedChars, "\n… hover truncated (limit 16000 characters).")
	case app.LspResultLocations:
		if len(res.Locations) == 0 {
			return "No results."
		}
		locs := res.Locations
		omitted := 0
		if len(locs) > maxRenderedLocations {
			omitted = len(locs) - maxRenderedLocations
			locs = locs[:maxRenderedLocations]
		}
		var order []string
		grouped := make(map[string][]string)
		for _, loc := range locs {
			file := displayURI(loc.URI, res.WorkspaceURI)
			if _, seen := grouped[file]; !seen {
				order = append(order, file)
			}
			entry := fmt.Sprintf("%s:%d:%d", file, loc.Range.Start.Line+1, loc.Range.Start.Character+1)
			grouped[file] = append(grouped[file], entry)
		}
		var lines []string
		for _, file := range order {
			lines = append(lines, grouped[file]...)
		}
		if omitted > 0 {
			lines = append(lines, fmt.Sprintf("… %d more locations omitted (limit %d).", omitted, maxRenderedLocations))
		}
		out := strings.Join(lines, "\n")
		return truncateRunesWithMarker(out, maxRenderedChars, "\n… locations truncated (limit 16000 characters).")
	default:
		return "No results."
	}
}
