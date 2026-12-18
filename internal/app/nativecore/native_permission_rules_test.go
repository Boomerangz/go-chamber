package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativePermissionRulesApplyBeforeSessionGrantsAndModes(t *testing.T) {
	call := domain.ModelToolCall{Name: "write", Arguments: json.RawMessage(`{"path":"protected.txt","content":"new"}`)}
	for _, tc := range []struct {
		name, mode                    string
		effect                        domain.NativePermissionEffect
		toolRequiresApproval, allowed bool
	}{
		{"deny in full access", "full-access", domain.NativePermissionDeny, true, false},
		{"deny overrides cached session grant", "auto", domain.NativePermissionDeny, true, false},
		{"deny applies to tools that normally skip approval", "auto", domain.NativePermissionDeny, false, false},
		{"allow skips the interactive request", "auto", domain.NativePermissionAllow, true, true},
		{"allow preserves read-only restriction", "read-only", domain.NativePermissionAllow, true, false},
		{"failure loading rules blocks execution", "full-access", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := &nativeTestTools{permission: tc.toolRequiresApproval}
			r := NewNativeRuntime(NativeRuntimeConfig{
				SessionID: "s", Tools: tools, PermissionMode: tc.mode,
				PermissionRule: func(_ context.Context, got domain.ModelToolCall) (domain.NativePermissionEffect, error) {
					if got.Name != call.Name || string(got.Arguments) != string(call.Arguments) {
						t.Fatalf("rule check = %+v", got)
					}
					if tc.effect == "" {
						return "", errors.New("database locked")
					}
					return tc.effect, nil
				},
			})
			t.Cleanup(func() { _ = r.Close() })
			if tc.name == "deny overrides cached session grant" {
				grant, _ := permissionGrant(call)
				r.grants[grant] = true
			}
			_, err := r.execute(t.Context(), "turn", call, false)
			if (err == nil) != tc.allowed || (tools.calls == 1) != tc.allowed {
				t.Fatalf("executed %d times, err = %v", tools.calls, err)
			}
			if tc.effect == domain.NativePermissionDeny && !strings.Contains(err.Error(), "permission rule") {
				t.Fatalf("missing rule denial: %v", err)
			}
		})
	}
}

func TestNativePermissionRuleAddedWhileRequestWaitsBlocksExecution(t *testing.T) {
	tools := &nativeTestTools{name: "read"}
	var denied atomic.Bool
	r := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s", Tools: tools, PermissionMode: "auto",
		PermissionRule: func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error) {
			if denied.Load() {
				return domain.NativePermissionDeny, nil
			}
			return domain.NativePermissionAsk, nil
		},
	})
	t.Cleanup(func() { _ = r.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := r.execute(ctx, "turn", domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"readme.md"}`)}, false)
		finished <- err
	}()
	for {
		select {
		case event := <-r.Events():
			if event.Type != domain.EventRequestOpened {
				continue
			}
			denied.Store(true)
			if err := r.Respond(ctx, event.Request.ID, app.RequestAnswer{Allow: true, AllowForSession: true}); err != nil {
				t.Fatal(err)
			}
			if err := <-finished; err == nil || !strings.Contains(err.Error(), "permission rule") || tools.calls != 0 {
				t.Fatalf("executed %d times, err = %v", tools.calls, err)
			}
			return
		case err := <-finished:
			t.Fatalf("explicit ask did not open a permission request: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestNativeReadOnlyShellDispatch(t *testing.T) {
	call := domain.ModelToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"git diff"}`)}
	for _, tc := range []struct {
		name, mode             string
		review, disableSandbox bool
		effect                 domain.NativePermissionEffect
		wantOutput, wantError  string
	}{
		{name: "read-only session", mode: "read-only", wantOutput: "sandboxed"},
		{name: "read-only review of full access session", mode: "full-access", review: true, wantOutput: "sandboxed"},
		{name: "full access", mode: "full-access", wantOutput: "unrestricted"},
		{name: "deny takes precedence", mode: "read-only", effect: domain.NativePermissionDeny, wantError: "Native permission rule"},
		{name: "allow cannot bypass missing sandbox", mode: "read-only", effect: domain.NativePermissionAllow, disableSandbox: true, wantError: "blocked in read-only mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := &nativeTestTools{name: "bash", permission: !tc.disableSandbox, exec: func(context.Context, domain.ModelToolCall) (string, error) {
				return "unrestricted", nil
			}}
			var shell app.NativeReadOnlyShell
			if !tc.disableSandbox {
				shell = func(context.Context, domain.ModelToolCall) (string, error) { return "sandboxed", nil }
			}
			r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Tools: tools, PermissionMode: tc.mode, ReadOnlyShell: shell,
				PermissionRule: func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error) {
					return tc.effect, nil
				},
			})
			t.Cleanup(func() { _ = r.Close() })
			output, err := r.executeTurnTool(t.Context(), "turn", call, nativeTurnOptions{autoReview: tc.review, reviewReadOnly: tc.review})
			if output != tc.wantOutput || (tc.wantError == "" && err != nil) || (tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError))) {
				t.Fatalf("output = %q, error = %v", output, err)
			}
		})
	}
}
