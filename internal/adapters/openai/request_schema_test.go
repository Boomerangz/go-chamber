package openai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestStructuredOutputRequestUsesProviderFormat(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
	strict := map[string]any{"name": "result", "strict": true, "schema": schema}
	for _, wire := range []Wire{OpenRouter, Codex} {
		t.Run(string(wire), func(t *testing.T) {
			client := Client{Wire: wire}
			body, err := client.requestBody(domain.ModelRequest{Model: "structured", OutputSchema: schema}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if wire == OpenRouter {
				want := map[string]any{"type": "json_schema", "json_schema": strict}
				if !reflect.DeepEqual(body["response_format"], want) ||
					!reflect.DeepEqual(body["provider"], map[string]bool{"require_parameters": true}) {
					t.Fatalf("format %+v, provider %+v", body["response_format"], body["provider"])
				}
				return
			}
			want := map[string]any{"format": map[string]any{"type": "json_schema", "name": "result", "strict": true, "schema": schema}}
			if !reflect.DeepEqual(body["text"], want) {
				t.Fatalf("text format %+v", body["text"])
			}
		})
	}
	if _, err := (&Client{Wire: OpenRouter}).requestBody(domain.ModelRequest{OutputSchema: json.RawMessage(`[]`)}, "test"); err == nil {
		t.Fatal("accepted non-object response schema")
	}
}
