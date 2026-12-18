package lsp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestTranslateCapabilitiesLocationsHoverAndFormatting(t *testing.T) {
	caps, err := parseInitializeResult(json.RawMessage(`{
		"capabilities": {
			"positionEncoding": "utf-16",
			"textDocumentSync": {"openClose": true, "change": 1},
			"definitionProvider": true,
			"referencesProvider": {},
			"implementationProvider": false,
			"hoverProvider": true
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if !caps.supports(app.LspGoToDefinition) || !caps.supports(app.LspFindReferences) || !caps.supports(app.LspHover) || caps.supports(app.LspGoToImplementation) {
		t.Fatalf("unexpected caps: %+v", caps)
	}

	// Non-UTF-16 (including explicit empty string) rejected
	for _, enc := range []string{"utf-8", ""} {
		if _, err := parseInitializeResult(json.RawMessage(`{"capabilities":{"positionEncoding":"` + enc + `"}}`)); err == nil {
			t.Fatalf("expected %q rejection", enc)
		} else {
			var lerr *app.LspError
			if !errors.As(err, &lerr) || lerr.Code != app.LspErrUnsupportedEncoding {
				t.Fatalf("for %q want LSP_UNSUPPORTED_ENCODING, got %v", enc, err)
			}
		}
	}

	// Extensions
	for in, want := range map[string]string{
		"a/b/foo.d.ts": ".ts",
		`C:\dir\A.GO`:  ".go",
		".bashrc":      "",
		"Makefile":     "",
		"dir.v1/file":  "",
	} {
		if got := finalExtension(in); got != want {
			t.Errorf("finalExtension(%q) = %q, want %q", in, got, want)
		}
	}

	// Locations: Location + LocationLink + URI relativization
	locs, err := parseLocationsResult(json.RawMessage(`[
		{"uri":"file:///ws/a%20b/main.go","range":{"start":{"line":4,"character":2},"end":{"line":4,"character":8}}},
		{"targetUri":"file:///outside/lib.go","targetSelectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":3}}}
	]`))
	if err != nil || len(locs) != 2 {
		t.Fatalf("locs = %+v, err=%v", locs, err)
	}
	rendered := formatLspResult(app.LspResult{
		Kind:         app.LspResultLocations,
		Locations:    locs,
		WorkspaceURI: "file:///ws",
	})
	if !strings.Contains(rendered, "a b/main.go:5:3") || !strings.Contains(rendered, "/outside/lib.go:1:1") {
		t.Fatalf("rendered locations = %q", rendered)
	}

	// Hover formats: MarkupContent, MarkedString array with language
	h, err := parseHoverResult(json.RawMessage(`{"contents":["intro",{"language":"go","value":"func Foo()"}]}`))
	if err != nil || h == nil || !strings.Contains(h.Contents, "```go\nfunc Foo()\n```") {
		t.Fatalf("hover = %+v, err=%v", h, err)
	}
	if got := formatLspResult(app.LspResult{Kind: app.LspResultHover, Hover: nil}); got != "No hover information." {
		t.Fatalf("empty hover = %q", got)
	}

	// Over 100 locations adds omission footer
	many := make([]app.LspLocation, 105)
	for i := range many {
		many[i] = app.LspLocation{URI: "file:///ws/a.go", Range: app.LspRange{Start: app.LspPosition{Line: i, Character: 0}}}
	}
	manyRendered := formatLspResult(app.LspResult{Kind: app.LspResultLocations, Locations: many, WorkspaceURI: "file:///ws"})
	if !strings.Contains(manyRendered, "… 5 more locations omitted (limit 100).") {
		t.Fatalf("missing omission footer: %s", manyRendered)
	}

	// Null / empty / malformed locations & hover + truncation + non-file URI
	if emptyLocs, err := parseLocationsResult(json.RawMessage(`null`)); err != nil || len(emptyLocs) != 0 {
		t.Fatalf("null locations = (%v, %v)", emptyLocs, err)
	}
	if _, err := parseLocationsResult(json.RawMessage(`123`)); err == nil {
		t.Fatal("expected malformed locations error")
	}
	if _, err := parseLocationsResult(json.RawMessage(`[{"uri":"file:///a.go","range":{"start":{"line":-1,"character":0},"end":{"line":0,"character":0}}}]`)); err == nil {
		t.Fatal("expected negative line error")
	}
	if _, err := parseLocationsResult(json.RawMessage(`[{"uri":"file:///a.go"}]`)); err == nil {
		t.Fatal("expected missing range error")
	}
	if hNull, err := parseHoverResult(json.RawMessage(`null`)); err != nil || hNull != nil {
		t.Fatalf("null hover = (%v, %v)", hNull, err)
	}
	if _, err := parseHoverResult(json.RawMessage(`{"contents":123}`)); err == nil {
		t.Fatal("expected malformed hover error")
	}
	if hRange, err := parseHoverResult(json.RawMessage(`{"contents":{"kind":"plaintext","value":"hi"},"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":2}}}`)); err != nil || hRange == nil || hRange.Range == nil {
		t.Fatalf("hover with range = (%+v, %v)", hRange, err)
	}
	if got := displayURI("untitled:foo", "file:///ws"); got != "untitled:foo" {
		t.Fatalf("non-file URI = %q", got)
	}
	if got := displayURI("file://server/share/main.go", "file:///share"); got != "file://server/share/main.go" {
		t.Fatalf("UNC remote file URI must stay verbatim, got %q", got)
	}
	if got := displayURI("file://localhost/ws/sub/a.go", "file:///ws"); got != "sub/a.go" {
		t.Fatalf("localhost file URI = %q", got)
	}
	trunc := truncateRunesWithMarker(strings.Repeat("Ж", 50), 20, "...")
	if !strings.HasSuffix(trunc, "...") || len([]rune(trunc)) != 20 {
		t.Fatalf("truncateRunesWithMarker = %q", trunc)
	}
}
