package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type officeTools struct {
	base    app.NativeTools
	session domain.SessionID
	roots   []string
	office  *sessionio.OfficeDocuments
}

func (t *officeTools) Definitions() []domain.ModelTool {
	var defs []domain.ModelTool
	if t.base != nil {
		defs = append(defs, t.base.Definitions()...)
	}
	if t.office != nil && t.office.Available() {
		defs = append(defs,
			domain.ModelTool{
				Name:        "document_convert",
				Description: "Convert an Office document (doc/docx/odt/xls/xlsx/ods/ppt/pptx/odp) to another format (e.g. pdf, docx, odt, txt, xlsx, ods, pptx, odp). Writes to session outputs.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {"type": "string", "description": "Workspace-relative or allowed absolute path"},
						"format": {"type": "string", "description": "Target format (pdf, docx, odt, txt, xlsx, ods, pptx, odp)"}
					},
					"required": ["path", "format"]
				}`),
			},
			domain.ModelTool{
				Name:        "document_recalculate",
				Description: "Recalculate spreadsheet formulas (xls/xlsx/ods -> xlsx/ods) and save the recalculated file to session outputs.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {"type": "string", "description": "Workspace-relative or allowed absolute path"},
						"format": {"type": "string", "description": "Target format: xlsx or ods"}
					},
					"required": ["path", "format"]
				}`),
			},
		)
	}
	return defs
}

func (t *officeTools) NeedsApproval(call domain.ModelToolCall) bool {
	switch call.Name {
	case "document_convert", "document_recalculate":
		return false
	}
	if t.base == nil {
		return true
	}
	return t.base.NeedsApproval(call)
}

func (t *officeTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	switch call.Name {
	case "document_convert", "document_recalculate":
		if t.office == nil || !t.office.Available() {
			return "", sessionio.ErrOfficeUnavailable
		}
		var in struct {
			Path   string `json:"path"`
			Format string `json:"format"`
		}
		if err := json.Unmarshal(call.Arguments, &in); err != nil {
			return "", err
		}
		resolved, err := t.resolveReadable(in.Path)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("path is not a regular file")
		}
		if info.Size() > sessionio.MaxOfficeInputBytes {
			return "", sessionio.ErrOfficeTooLarge
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return "", err
		}
		ext := filepath.Ext(resolved)
		base := strings.TrimSuffix(filepath.Base(resolved), ext)

		var outPath string
		var n int64
		verb := "Converted"
		if call.Name == "document_recalculate" {
			verb = "Recalculated"
			outPath, n, err = t.office.Recalculate(ctx, t.session, data, ext, in.Format, base)
		} else {
			outPath, n, err = t.office.Convert(ctx, t.session, data, ext, in.Format, base)
		}
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s %s to %s (%d bytes): %s", verb, in.Path, in.Format, n, outPath), nil
	}
	if t.base == nil {
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
	return t.base.Execute(ctx, call)
}

func (t *officeTools) resolveReadable(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("path is required")
	}
	var candidate string
	if filepath.IsAbs(p) {
		candidate = filepath.Clean(p)
	} else if len(t.roots) > 0 {
		candidate = filepath.Join(t.roots[0], p)
	} else {
		return "", errors.New("no workspace root")
	}
	realPath, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	for _, root := range t.roots {
		if root == "" {
			continue
		}
		realRoot, rerr := filepath.EvalSymlinks(root)
		if rerr != nil {
			continue
		}
		rel, relErr := filepath.Rel(realRoot, realPath)
		if relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return realPath, nil
		}
	}
	return "", sessionio.ErrWorkspaceOutside
}
