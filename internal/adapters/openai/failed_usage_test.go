package openai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestStreamPreservesReportedUsageOnFailure(t *testing.T) {
	for _, tc := range []struct {
		wire Wire
		data string
	}{
		{ChatCompletions, `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"pending","function":{"name":"write","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"cost":0.002}}`},
		{Responses, `{"type":"response.incomplete","response":{"status":"incomplete","usage":{"input_tokens":11,"output_tokens":3,"cost":0.002},"output":[{"type":"function_call","call_id":"pending","name":"write","arguments":"{}"}]}}`},
	} {
		t.Run(string(tc.wire), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: %s\n\n", tc.data)
			}))
			defer server.Close()
			client := &Client{Wire: tc.wire, BaseURL: server.URL}
			got, err := client.Stream(t.Context(), domain.ModelRequest{Model: "test"}, nil)
			if err == nil || len(got.Message.ToolCalls) != 0 || got.Usage.Input != 11 || got.Usage.Output != 3 ||
				got.Usage.CostUSD == nil || *got.Usage.CostUSD != 0.002 {
				t.Fatalf("failed request returned %+v, %v", got, err)
			}
		})
	}
}
