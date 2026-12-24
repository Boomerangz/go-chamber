package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const lspToolTimeout = 60 * time.Second

var lspToolSpec = domain.ModelTool{
	Name:        "lsp",
	Description: "Query a language server for precise code navigation. operation is one of goToDefinition, findReferences, goToImplementation, hover. line and character are one-based UTF-16 cursor coordinates. findReferences includes the declaration. Use grep/read for ordinary navigation; use lsp when textual matches are ambiguous or before a change requires precise definitions, implementations, or references.",
	Parameters: json.RawMessage(`{
		"type":"object",
		"properties":{
			"operation":{"type":"string","enum":["goToDefinition","findReferences","goToImplementation","hover"],"description":"goToDefinition, findReferences, goToImplementation, or hover."},
			"file_path":{"type":"string","description":"The source file to query, relative to the workspace or absolute."},
			"line":{"type":"integer","minimum":1,"description":"One-based line of the cursor."},
			"character":{"type":"integer","minimum":1,"description":"One-based UTF-16 column of the cursor."}
		},
		"required":["operation","file_path","line","character"],
		"additionalProperties":false
	}`),
}

// Provider supplies the read-only lsp tool to Native runtimes when at least one
// language server is enabled for the session.
type Provider struct {
	Settings *nativecore.NativeLSPSettings
}

func (Provider) Name() string { return "lsp" }

func (p Provider) Build(ctx context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if p.Settings == nil || !build.Selected.Allows("lsp", "lsp") {
		return &binding{}, nil
	}
	svc := NewService(func(c context.Context) ([]nativecore.LSPServer, error) {
		return p.Settings.EffectiveForRequest(c, build.Request)
	})
	_, _ = svc.Prepare(ctx)
	return &binding{
		service: svc,
		cwd:     build.Request.Cwd,
	}, nil
}

type binding struct {
	service *Service
	cwd     string
}

func (b *binding) Tools() []extensions.Tool {
	if b.service == nil || !b.service.Available() {
		return nil
	}
	return []extensions.Tool{{
		Spec:          lspToolSpec,
		Group:         "lsp",
		Timeout:       lspToolTimeout,
		NeedsApproval: func(domain.ModelToolCall) bool { return false },
		Execute:       b.execute,
	}}
}

func (b *binding) Prepare(ctx context.Context) ([]string, error) {
	if b.service == nil {
		return nil, nil
	}
	return b.service.Prepare(ctx)
}

func (b *binding) Close() error {
	if b.service == nil {
		return nil
	}
	return b.service.Close()
}

func (b *binding) execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	var in struct {
		Operation string `json:"operation"`
		FilePath  string `json:"file_path"`
		Line      *int   `json:"line"`
		Character *int   `json:"character"`
	}
	dec := json.NewDecoder(bytes.NewReader(call.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || dec.More() {
		return "", &app.LspError{Code: app.LspErrInvalidArgs, Message: "invalid tool arguments"}
	}
	op := app.LspOperation(in.Operation)
	switch op {
	case app.LspGoToDefinition, app.LspFindReferences, app.LspGoToImplementation, app.LspHover:
	default:
		return "", &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("unsupported operation %q", in.Operation)}
	}
	if strings.TrimSpace(in.FilePath) == "" {
		return "", &app.LspError{Code: app.LspErrInvalidArgs, Message: "file_path is required"}
	}
	if in.Line == nil || *in.Line < 1 || in.Character == nil || *in.Character < 1 {
		return "", &app.LspError{Code: app.LspErrInvalidArgs, Message: "line and character must be integers >= 1"}
	}
	if strings.TrimSpace(b.cwd) == "" {
		return "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: "workspace root is required"}
	}
	res, err := b.service.Query(ctx, app.LspQuery{
		Operation:     op,
		FilePath:      in.FilePath,
		Position:      app.LspPosition{Line: *in.Line - 1, Character: *in.Character - 1},
		WorkspaceRoot: b.cwd,
	})
	if err != nil {
		return "", err
	}
	return formatLspResult(res), nil
}
