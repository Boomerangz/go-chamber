package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestContextToolSelection(t *testing.T) {
	for _, set := range []string{"default", "context", "coding", "orchestration", "read-only"} {
		res, err := NewToolRegistry().ResolveSelection(ToolSelection{ToolSets: []string{set}})
		policy := PolicyForSelection(res)
		if err != nil || !policy.Allows("context_status") || policy.Allows("context_compact") != (set != "read-only") {
			t.Errorf("%s: %v, %v", set, policy, err)
		}
	}
}

func TestBackgroundJobToolSelection(t *testing.T) {
	registry := NewToolRegistry()
	for _, set := range []string{"default", "coding"} {
		selection, err := registry.ResolveSelection(ToolSelection{ToolSets: []string{set}})
		if err != nil {
			t.Fatal(err)
		}
		policy := PolicyForSelection(selection)
		for _, name := range []string{"job_wait", "job_notify"} {
			if !policy.Allows(name) {
				t.Errorf("%s excludes %s", set, name)
			}
			if !slices.ContainsFunc(registry.Catalog().Tools, func(tool ToolInfo) bool { return tool.Name == name && tool.Group == "jobs" }) {
				t.Errorf("catalog excludes %s", name)
			}
		}
	}
}

type staticBinding struct {
	tools         []Tool
	closed        int
	prepared      int
	prepareNames  []string
	readOnlyShell app.NativeReadOnlyShell
	delegate      func(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
}

func (b *staticBinding) Tools() []Tool { return b.tools }
func (b *staticBinding) Close() error  { b.closed++; return nil }
func (b *staticBinding) Prepare(context.Context) ([]string, error) {
	b.prepared++
	return b.prepareNames, nil
}
func (b *staticBinding) ReadOnlyShell() app.NativeReadOnlyShell { return b.readOnlyShell }
func (b *staticBinding) DelegateNative(ctx context.Context, in app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	if b.delegate == nil {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	return b.delegate(ctx, in, title)
}

type testProvider struct {
	name  string
	build func(context.Context, ToolBuild) (ToolBinding, error)
}

func (p testProvider) Name() string { return p.name }
func (p testProvider) Build(ctx context.Context, build ToolBuild) (ToolBinding, error) {
	return p.build(ctx, build)
}

func testTool(name, group string, calls *atomic.Int32) Tool {
	return Tool{
		Spec:          domain.ModelTool{Name: name, Parameters: json.RawMessage(`{"type":"object"}`)},
		Group:         group,
		NeedsApproval: func(domain.ModelToolCall) bool { return group != "files" },
		Execute: func(context.Context, domain.ModelToolCall) (string, error) {
			calls.Add(1)
			return "ran " + name, nil
		},
	}
}

func TestToolRegistryRegistrationValidation(t *testing.T) {
	r := NewToolRegistry()
	provider := testProvider{name: "one", build: func(context.Context, ToolBuild) (ToolBinding, error) { return nil, nil }}
	if err := r.RegisterProvider(provider); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterProvider(provider); err == nil {
		t.Fatal("duplicate provider accepted")
	}
	if err := r.RegisterProvider(nil); err == nil {
		t.Fatal("nil provider accepted")
	}
	if err := r.RegisterProvider(testProvider{}); err == nil {
		t.Fatal("unnamed provider accepted")
	}
	if err := r.RegisterToolSet(ToolSet{Name: "default"}); err == nil {
		t.Fatal("duplicate tool set accepted")
	}
	if err := r.RegisterToolSet(ToolSet{Name: "Custom Set"}); err == nil {
		t.Fatal("invalid tool set name accepted")
	}
	catalog := r.Catalog()
	for _, name := range []string{"default", "read-only", "coding", "orchestration", "knowledge", "mcp"} {
		if !slices.ContainsFunc(catalog.Sets, func(set ToolSetInfo) bool { return set.Name == name }) {
			t.Errorf("built-in set %q missing", name)
		}
	}
	if len(catalog.Groups) == 0 || len(catalog.Tools) == 0 {
		t.Fatalf("catalog metadata missing: %+v", catalog)
	}
}

func TestToolRegistrySelectionFiltersAndRejectsDisabledTools(t *testing.T) {
	var readCalls, spawnCalls, knowledgeCalls, mcpCalls atomic.Int32
	r := NewToolRegistry()
	providers := []ToolProvider{
		testProvider{name: "workspace", build: func(context.Context, ToolBuild) (ToolBinding, error) {
			return &staticBinding{tools: []Tool{testTool("read", "files", &readCalls), testTool("write", "files", &readCalls), testTool("bash", "shell", &readCalls)}}, nil
		}},
		testProvider{name: "agents", build: func(context.Context, ToolBuild) (ToolBinding, error) {
			return &staticBinding{tools: []Tool{testTool("spawn_agent", "agents", &spawnCalls)}}, nil
		}},
		testProvider{name: "knowledge", build: func(context.Context, ToolBuild) (ToolBinding, error) {
			return &staticBinding{tools: []Tool{testTool("project_knowledge", "knowledge", &knowledgeCalls)}}, nil
		}},
		testProvider{name: "mcp", build: func(_ context.Context, build ToolBuild) (ToolBinding, error) {
			if !build.Selected.GroupAllowed("mcp") {
				return &staticBinding{}, nil
			}
			return &staticBinding{tools: []Tool{testTool("mcp_srv_tool", "mcp", &mcpCalls)}, prepareNames: []string{"mcp_srv_tool"}}, nil
		}},
	}
	for _, p := range providers {
		if err := r.RegisterProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name      string
		selection ToolSelection
		want      []string
	}{
		{"default", ToolSelection{}, []string{"read", "write", "bash", "spawn_agent", "project_knowledge", "mcp_srv_tool"}},
		{"read-only", ToolSelection{ToolSets: []string{"read-only"}}, []string{"read", "project_knowledge"}},
		{"coding", ToolSelection{ToolSets: []string{"coding"}}, []string{"read", "write", "bash"}},
		{"orchestration", ToolSelection{ToolSets: []string{"orchestration"}}, []string{"spawn_agent"}},
		{"knowledge", ToolSelection{ToolSets: []string{"knowledge"}}, []string{"project_knowledge"}},
		{"mcp", ToolSelection{ToolSets: []string{"mcp"}}, []string{"mcp_srv_tool"}},
		{"union and exclude", ToolSelection{ToolSets: []string{"coding", "orchestration"}, ExcludeTools: []string{"bash"}}, []string{"read", "write", "spawn_agent"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tools, err := r.Build(context.Background(), ToolBuild{}, tc.selection)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, def := range tools.Definitions() {
				names = append(names, def.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Fatalf("definitions = %v, want %v", names, tc.want)
			}
			if tc.name == "read-only" {
				if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "write"}); err == nil {
					t.Fatal("disabled tool executed")
				}
				if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "unknown"}); err == nil {
					t.Fatal("unknown tool executed")
				}
				if tools.NeedsApproval(domain.ModelToolCall{Name: "write"}) != true {
					t.Fatal("disabled tool should require approval if asked")
				}
				if tools.NeedsApproval(domain.ModelToolCall{Name: "read"}) {
					t.Fatal("read should not need approval")
				}
			}
		})
	}
	if _, err := r.ResolveSelection(ToolSelection{ToolSets: []string{"missing"}}); err == nil {
		t.Fatal("unknown set resolved")
	}
	if _, err := r.Build(context.Background(), ToolBuild{}, ToolSelection{ToolSets: []string{"missing"}}); err == nil {
		t.Fatal("build with unknown set succeeded")
	}
}

func TestToolRegistryAggregatesCapabilitiesAndClosesOnErrors(t *testing.T) {
	r := NewToolRegistry()
	var calls atomic.Int32
	closed := 0
	shell := func(context.Context, domain.ModelToolCall) (string, error) { return "sandboxed", nil }
	prepared := false
	_ = shell
	bindingTools := func() []Tool {
		tools := []Tool{testTool("read", "files", &calls)}
		if prepared {
			tools = append(tools, testTool("dynamic", "mcp", &calls))
		}
		return tools
	}
	delegate := func(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error) {
		return domain.SessionSnapshot{ID: "child"}, nil
	}
	dynamic := &dynamicTestBinding{fn: bindingTools, shell: shell, delegateFn: delegate, prepare: func() ([]string, error) {
		prepared = true
		return []string{"dynamic"}, nil
	}, closeFn: func() { closed++ }}
	if err := r.RegisterProvider(testProvider{name: "dynamic", build: func(context.Context, ToolBuild) (ToolBinding, error) { return dynamic, nil }}); err != nil {
		t.Fatal(err)
	}
	tools, err := r.Build(context.Background(), ToolBuild{}, ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Definitions()) != 1 {
		t.Fatalf("initial definitions = %+v", tools.Definitions())
	}
	changed, err := tools.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(context.Background())
	if err != nil || !slices.Equal(changed, []string{"dynamic"}) {
		t.Fatalf("prepare = %v, %v", changed, err)
	}
	if defs := tools.Definitions(); len(defs) != 2 || defs[1].Name != "dynamic" {
		t.Fatalf("definitions after prepare = %+v", defs)
	}
	if got := tools.(interface {
		ReadOnlyShell() app.NativeReadOnlyShell
	}).ReadOnlyShell(); got == nil {
		t.Fatal("read-only shell lost")
	} else if out, err := got(context.Background(), domain.ModelToolCall{}); err != nil || out != "sandboxed" {
		t.Fatalf("shell = %q, %v", out, err)
	}
	snap, err := tools.(interface {
		DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	}).DelegateNative(context.Background(), app.NativeDelegationInput{Task: "x"}, "t")
	if err != nil || snap.ID != "child" {
		t.Fatalf("delegate = %+v, %v", snap, err)
	}
	if _, err := tools.(interface {
		DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	}).DelegateNative(context.Background(), app.NativeDelegationInput{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "read"}); err != nil {
		t.Fatal(err)
	}
	if err := tools.(interface{ Close() error }).Close(); err != nil || closed != 1 {
		t.Fatalf("close = %v, closed %d", err, closed)
	}

	// Delegate is unavailable when the agents selection excludes spawn_agent.
	noAgents, err := r.Build(context.Background(), ToolBuild{}, ToolSelection{ToolSets: []string{"read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noAgents.(interface {
		DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	}).DelegateNative(context.Background(), app.NativeDelegationInput{}, ""); !errors.Is(err, app.ErrNativeDelegationUnavailable) {
		t.Fatalf("delegate with agents disabled = %v", err)
	}

	// Build failure closes already-opened bindings.
	before := closed
	closedBinding := &trackingBinding{closed: &closed}
	r2 := NewToolRegistry()
	_ = r2.RegisterProvider(testProvider{name: "first", build: func(context.Context, ToolBuild) (ToolBinding, error) { return closedBinding, nil }})
	_ = r2.RegisterProvider(testProvider{name: "second", build: func(context.Context, ToolBuild) (ToolBinding, error) { return nil, errors.New("boom") }})
	if _, err := r2.Build(context.Background(), ToolBuild{}, ToolSelection{}); err == nil || closed != before+1 {
		t.Fatalf("build error = %v, closed %d", err, closed)
	}

	// Duplicate tool names fail the build and close bindings.
	r3 := NewToolRegistry()
	_ = r3.RegisterProvider(testProvider{name: "a", build: func(context.Context, ToolBuild) (ToolBinding, error) {
		return &staticBinding{tools: []Tool{testTool("same", "files", &calls)}}, nil
	}})
	_ = r3.RegisterProvider(testProvider{name: "b", build: func(context.Context, ToolBuild) (ToolBinding, error) {
		return &staticBinding{tools: []Tool{testTool("same", "files", &calls)}}, nil
	}})
	if _, err := r3.Build(context.Background(), ToolBuild{}, ToolSelection{}); err == nil {
		t.Fatal("duplicate tool names accepted")
	}
}

type dynamicTestBinding struct {
	fn         func() []Tool
	shell      app.NativeReadOnlyShell
	delegateFn func(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	prepare    func() ([]string, error)
	closeFn    func()
}

func (b *dynamicTestBinding) Tools() []Tool { return b.fn() }
func (b *dynamicTestBinding) Prepare(context.Context) ([]string, error) {
	return b.prepare()
}
func (b *dynamicTestBinding) Close() error {
	if b.closeFn != nil {
		b.closeFn()
	}
	return nil
}
func (b *dynamicTestBinding) ReadOnlyShell() app.NativeReadOnlyShell { return b.shell }
func (b *dynamicTestBinding) DelegateNative(ctx context.Context, in app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	if b.delegateFn == nil {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	return b.delegateFn(ctx, in, title)
}

type trackingBinding struct{ closed *int }

func (b *trackingBinding) Tools() []Tool { return nil }
func (b *trackingBinding) Close() error  { *b.closed++; return nil }

type legacyBase struct {
	blocked   bool
	calls     int
	prepared  int
	closed    int
	shellUsed bool
	delegated bool
}

func (b *legacyBase) Definitions() []domain.ModelTool {
	return []domain.ModelTool{{Name: "read"}, {Name: "write"}}
}
func (b *legacyBase) NeedsApproval(call domain.ModelToolCall) bool { return call.Name != "read" }
func (b *legacyBase) Execute(_ context.Context, call domain.ModelToolCall) (string, error) {
	b.calls++
	return "base " + call.Name, nil
}
func (b *legacyBase) Prepare(context.Context) ([]string, error) {
	b.prepared++
	return []string{"read"}, nil
}
func (b *legacyBase) Close() error { b.closed++; return nil }
func (b *legacyBase) ExecuteReadOnlyShell(context.Context, domain.ModelToolCall) (string, error) {
	b.shellUsed = true
	return "shell", nil
}
func (b *legacyBase) DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error) {
	b.delegated = true
	return domain.SessionSnapshot{ID: "delegated"}, nil
}

func TestLegacyBindingPreservesBehaviourAndCapabilities(t *testing.T) {
	base := &legacyBase{}
	binding := LegacyBinding(base, map[string]string{"read": "files", "write": "files"}, nil)
	tools := binding.Tools()
	if len(tools) != 2 || tools[0].Spec.Name != "read" || tools[0].Group != "files" || tools[0].NeedsApproval(domain.ModelToolCall{Name: "read"}) {
		t.Fatalf("tools = %+v", tools)
	}
	if !tools[1].NeedsApproval(domain.ModelToolCall{Name: "write"}) {
		t.Fatal("write approval lost")
	}
	out, err := tools[0].Execute(context.Background(), domain.ModelToolCall{Name: "read"})
	if err != nil || out != "base read" || base.calls != 1 {
		t.Fatalf("execute = %q, %v, calls %d", out, err, base.calls)
	}
	caps, ok := binding.(interface {
		Prepare(context.Context) ([]string, error)
		Close() error
		ReadOnlyShell() app.NativeReadOnlyShell
		DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	})
	if !ok {
		t.Fatalf("legacy binding lost capabilities: %T", binding)
	}
	names, err := caps.Prepare(context.Background())
	if err != nil || !slices.Equal(names, []string{"read"}) || base.prepared != 1 {
		t.Fatalf("prepare = %v, %v", names, err)
	}
	if err := caps.Close(); err != nil || base.closed != 1 {
		t.Fatalf("close = %v, closed %d", err, base.closed)
	}
	if shell := caps.ReadOnlyShell(); shell == nil {
		t.Fatal("read-only shell not detected")
	} else if _, err := shell(context.Background(), domain.ModelToolCall{}); err != nil || !base.shellUsed {
		t.Fatalf("shell err = %v used=%v", err, base.shellUsed)
	}
	if snap, err := caps.DelegateNative(context.Background(), app.NativeDelegationInput{}, ""); err != nil || snap.ID != "delegated" || !base.delegated {
		t.Fatalf("delegate = %+v, %v", snap, err)
	}
	limited := LegacyBinding(base, map[string]string{"read": "files"}, []string{"read"})
	if got := limited.Tools(); len(got) != 1 || got[0].Spec.Name != "read" {
		t.Fatalf("limited tools = %+v", got)
	}
}

func TestToolAggregateConcurrentAccess(t *testing.T) {
	r := NewToolRegistry()
	var calls atomic.Int32
	_ = r.RegisterProvider(testProvider{name: "workspace", build: func(context.Context, ToolBuild) (ToolBinding, error) {
		return &staticBinding{tools: []Tool{testTool("read", "files", &calls), testTool("write", "files", &calls)}}, nil
	}})
	tools, err := r.Build(context.Background(), ToolBuild{}, ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = tools.Definitions()
				_ = tools.NeedsApproval(domain.ModelToolCall{Name: "write"})
				_, _ = tools.Execute(context.Background(), domain.ModelToolCall{Name: "read"})
				_, _ = tools.Execute(context.Background(), domain.ModelToolCall{Name: "disabled"})
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 800 {
		t.Fatalf("calls = %d", calls.Load())
	}
}
