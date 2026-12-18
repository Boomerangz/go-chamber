package nativecore

import (
	"context"
	"fmt"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeTurnStepLimitIsReadOncePerTurn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial int
		want    int
	}{
		{name: "default", want: 100},
		{name: "configured", initial: 102, want: 102},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limit, loads, requests := tc.initial, 0, 0
			tools := &nativeTestTools{}
			cfg := NativeRuntimeConfig{
				SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"},
				Tools: tools, Repo: &nativeMemory{},
				Model: nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
					requests++
					limit = 3
					call := domain.ModelToolCall{ID: fmt.Sprint(requests), Name: "write"}
					return domain.ModelResult{Message: domain.ModelMessage{ToolCalls: []domain.ModelToolCall{call}}}, nil
				}),
			}
			if tc.initial != 0 {
				cfg.LoadTurnStepLimit = func(context.Context) (int, error) {
					loads++
					return limit, nil
				}
			}
			r := NewNativeRuntime(cfg)
			t.Cleanup(func() { _ = r.Close() })
			wantLimits := []int{tc.want}
			if tc.initial != 0 {
				wantLimits = append(wantLimits, 3)
			}
			wantTotal := 0
			for i, want := range wantLimits {
				if err := r.Send(t.Context(), domain.TurnID(fmt.Sprint(i)), "keep going"); err != nil {
					t.Fatal(err)
				}
				events := nativeEnd(t, r)
				result := events[len(events)-1].Result
				wantError := fmt.Sprintf("native turn reached the %d-step limit; send a message to continue", want)
				wantTotal += want
				if result == nil || !result.IsError || result.Error != wantError || requests != wantTotal || tools.calls != wantTotal {
					t.Fatalf("turn %d: result = %+v, requests = %d, tool calls = %d", i, result, requests, tools.calls)
				}
			}
			if tc.initial != 0 && loads != len(wantLimits) {
				t.Fatalf("loaded limit %d times for %d turns", loads, len(wantLimits))
			}
		})
	}
}
