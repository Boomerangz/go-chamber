package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDynamicMCPReplacesToolsBetweenTurnsAndKeepsHealthyServers(t *testing.T) {
	ctx := context.Background()
	server := sdk.NewServer(&sdk.Implementation{Name: "fake", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "lookup", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "found"}}}, nil
	})
	service := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	defer service.Close()
	configs := []Config{{Name: "first", URL: service.URL}, {Name: "broken", Command: "/missing-native-mcp-for-test"}}
	var loadErr error
	tools := NewDynamic(emptyTools{}, t.TempDir(), func(context.Context) ([]Config, error) { return configs, loadErr })
	defer func() { _ = tools.Close() }()
	if names, err := tools.Prepare(ctx); len(names) != 1 || names[0] != "mcp_first_lookup" || err == nil {
		t.Fatalf("first prepare: %v %v", names, err)
	}
	if defs := tools.Definitions(); len(defs) != 1 || defs[0].Name != "mcp_first_lookup" {
		t.Fatalf("definitions: %+v", defs)
	}
	if !tools.NeedsApproval(domain.ModelToolCall{Name: "mcp_first_lookup"}) {
		t.Fatal("MCP must still require approval")
	}
	got, err := tools.Execute(ctx, domain.ModelToolCall{Name: "mcp_first_lookup", Arguments: json.RawMessage(`{}`)})
	if err != nil || !strings.Contains(got, "found") {
		t.Fatalf("remote call: %q %v", got, err)
	}
	got, err = tools.Execute(ctx, domain.ModelToolCall{Name: "local"})
	if err != nil || got != "local" || tools.NeedsApproval(domain.ModelToolCall{Name: "local"}) {
		t.Fatalf("local call: %q %v", got, err)
	}
	configs = []Config{{Name: "second", URL: service.URL}}
	if names, err := tools.Prepare(ctx); len(names) != 2 || err != nil {
		t.Fatalf("prepare after update: %v %v", names, err)
	}
	if defs := tools.Definitions(); len(defs) != 1 || defs[0].Name != "mcp_second_lookup" {
		t.Fatalf("definitions after update: %+v", defs)
	}
	if names, err := tools.Prepare(ctx); len(names) != 0 || err != nil {
		t.Fatalf("unchanged prepare: %v %v", names, err)
	}
	loadErr = errors.New("database error")
	if names, err := tools.Prepare(ctx); len(names) != 1 || names[0] != "mcp_second_lookup" || err == nil || len(tools.Definitions()) != 0 {
		t.Fatalf("load failure left previous tools accessible: %v %v %+v", names, err, tools.Definitions())
	}
}
