package extensions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/dsx/internal/app"

	"github.com/igorzygin/dsx/internal/domain"
)

// Tool is one executable model tool supplied by a ToolProvider.
type Tool struct {
	Spec          domain.ModelTool
	Group         string // files | shell | plan | interaction | agents | knowledge | mcp | skills | web
	Timeout       time.Duration
	NeedsApproval func(domain.ModelToolCall) bool
	Execute       func(context.Context, domain.ModelToolCall) (string, error)
	ExecuteImage  func(context.Context, domain.ModelToolCall) (string, domain.ModelImage, error)
}

// ToolSet is a named selection of tool groups and individual tool names.
type ToolSet struct {
	Name        string
	Description string
	Groups      []string
	Tools       []string
}

type ToolSetInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	Tools       []string `json:"tools,omitempty"`
}

type ToolInfo struct {
	Name  string `json:"name"`
	Group string `json:"group,omitempty"`
}

type ToolSetCatalog struct {
	Sets   []ToolSetInfo `json:"sets"`
	Groups []string      `json:"groups"`
	Tools  []ToolInfo    `json:"tools"`
}

// ToolBuild carries the per-runtime input providers assemble tools from.
type ToolBuild struct {
	Request             app.StartRequest
	Conversation        ConversationMeta
	Preset              domain.AgentPreset
	Emit                func(domain.Event)
	ModelSupportsImages bool
	// Selected is filled by the registry before providers are built so a
	// provider can skip opening costly connections (a disabled MCP group).
	Selected ResolvedToolSelection
}

// ConversationMeta is the journal identity and effective settings a provider
// needs while assembling a runtime's tools.
type ConversationMeta struct {
	ID             string
	Parent         string
	Depth          int
	Background     bool
	Model          string
	Effort         string
	PermissionMode string
	ChatWorkspace  domain.SessionID
}

type ToolProvider interface {
	Name() string
	Build(ctx context.Context, build ToolBuild) (ToolBinding, error)
}

type ToolBinding interface {
	Tools() []Tool
	// Optional capabilities are discovered with type assertions:
	// Prepare(context.Context) ([]string, error), io.Closer,
	// ReadOnlyShell() app.NativeReadOnlyShell, DelegateNative(...).
}

type ToolSelection struct {
	ToolSets     []string
	ExcludeTools []string
}

func SelectionFromPreset(p domain.AgentPreset) ToolSelection {
	return ToolSelection{ToolSets: append([]string(nil), p.ToolSets...), ExcludeTools: append([]string(nil), p.ExcludeTools...)}
}

// ResolvedToolSelection is a selection expanded against the registry.
type ResolvedToolSelection struct {
	Resolved   bool
	AllGroups  bool
	DefaultSet bool
	Groups     map[string]bool
	Tools      map[string]bool
	Exclude    map[string]bool
}

// Allows reports whether a tool in group with name is enabled. The zero
// value allows everything, preserving behaviour when no registry is wired.
func (s ResolvedToolSelection) Allows(group, name string) bool {
	if s.Exclude[name] {
		return false
	}
	if !s.Resolved {
		return true
	}
	if s.AllGroups {
		return true
	}
	if group != "" && s.Groups[group] {
		return true
	}
	if group == "" && s.DefaultSet {
		return true
	}
	return s.Tools[name]
}

// GroupAllowed reports whether any tool of group may be included; MCP uses
// it to avoid connecting when its group is disabled.
func (s ResolvedToolSelection) GroupAllowed(group string) bool {
	if !s.Resolved || s.AllGroups {
		return true
	}
	return s.Groups[group]
}

// ToolPolicy controls runtime-owned tools (update_plan, ask_user) that are
// not supplied by a ToolProvider.
type ToolPolicy struct {
	// Allowed nil means every runtime tool is enabled (backward compatible).
	Allowed map[string]bool
}

func (p ToolPolicy) Allows(name string) bool {
	if p.Allowed == nil {
		return true
	}
	return p.Allowed[name]
}

func PolicyForSelection(res ResolvedToolSelection) ToolPolicy {
	return ToolPolicy{Allowed: map[string]bool{
		"update_plan":     res.Allows("plan", "update_plan"),
		"ask_user":        res.Allows("interaction", "ask_user"),
		"render_page":     res.Allows("interaction", "render_page"),
		"todo_write":      res.Allows("todo", "todo_write"),
		"context_status":  res.Allows("context", "context_status"),
		"context_compact": res.Allows("context", "context_compact"),
		"get_goal":        res.Allows("goals", "get_goal"),
		"create_goal":     res.Allows("goals", "create_goal"),
		"update_goal":     res.Allows("goals", "update_goal"),
		"schedule_list":   res.Allows("schedule", "schedule_list"),
		"schedule_view":   res.Allows("schedule", "schedule_view"),
		"schedule_create": res.Allows("schedule", "schedule_create"),
		"schedule_edit":   res.Allows("schedule", "schedule_edit"),
		"job_output":      res.Allows("jobs", "job_output"),
		"job_wait":        res.Allows("jobs", "job_wait"),
		"job_notify":      res.Allows("jobs", "job_notify"),
		"job_list":        res.Allows("jobs", "job_list"),
		"job_kill":        res.Allows("jobs", "job_kill"),
		"workflow":        res.Allows("workflow", "workflow"),
	}}
}

type toolRegistryProvider struct {
	name string
	p    ToolProvider
}

type ToolRegistry struct {
	mu        sync.RWMutex
	providers []toolRegistryProvider
	provider  map[string]bool
	sets      map[string]ToolSet
	setOrder  []string
}

var presetSetName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

var standardToolGroups = []string{"files", "shell", "plan", "interaction", "agents", "team", "workflow", "knowledge", "mcp", "skills", "web", "todo", "context", "goals", "schedule", "jobs", "sessions", "lsp"}

var builtinToolInfos = []ToolInfo{
	{Name: "read", Group: "files"},
	{Name: "read_image", Group: "files"},
	{Name: "write", Group: "files"},
	{Name: "edit", Group: "files"},
	{Name: "apply_patch", Group: "files"},
	{Name: "ls", Group: "files"},
	{Name: "find", Group: "files"},
	{Name: "grep", Group: "files"},
	{Name: "document_convert", Group: "files"},
	{Name: "document_recalculate", Group: "files"},
	{Name: "bash", Group: "shell"},
	{Name: "update_plan", Group: "plan"},
	{Name: "ask_user", Group: "interaction"},
	{Name: "render_page", Group: "interaction"},
	{Name: "spawn_agent", Group: "agents"},
	{Name: "list_agents", Group: "agents"},
	{Name: "list_models", Group: "agents"},
	{Name: "wait_agent", Group: "agents"},
	{Name: "send_agent", Group: "agents"},
	{Name: "stop_agent", Group: "agents"},
	{Name: "team_task_create", Group: "team"},
	{Name: "team_task_list", Group: "team"},
	{Name: "team_task_get", Group: "team"},
	{Name: "team_task_update", Group: "team"},
	{Name: "workflow", Group: "workflow"},
	{Name: "project_knowledge", Group: "knowledge"},
	{Name: "skill", Group: "skills"},
	{Name: "web_search", Group: "web"},
	{Name: "web_fetch", Group: "web"},
	{Name: "todo_write", Group: "todo"},
	{Name: "context_status", Group: "context"},
	{Name: "context_compact", Group: "context"},
	{Name: "get_goal", Group: "goals"},
	{Name: "create_goal", Group: "goals"},
	{Name: "update_goal", Group: "goals"},
	{Name: "schedule_list", Group: "schedule"},
	{Name: "schedule_view", Group: "schedule"},
	{Name: "schedule_create", Group: "schedule"},
	{Name: "schedule_edit", Group: "schedule"},
	{Name: "job_output", Group: "jobs"},
	{Name: "job_wait", Group: "jobs"},
	{Name: "job_notify", Group: "jobs"},
	{Name: "job_list", Group: "jobs"},
	{Name: "job_kill", Group: "jobs"},
	{Name: "session_search", Group: "sessions"},
	{Name: "session_read", Group: "sessions"},
	{Name: "session_send_message", Group: "sessions"},
	{Name: "lsp", Group: "lsp"},
}

func NewToolRegistry() *ToolRegistry {
	r := &ToolRegistry{provider: map[string]bool{}, sets: map[string]ToolSet{}}
	for _, set := range []ToolSet{
		{Name: "default", Description: "All standard Native tools", Groups: append([]string(nil), standardToolGroups...)},
		{Name: "read-only", Description: "Inspect files without changing them", Groups: []string{"plan", "interaction", "knowledge", "lsp"}, Tools: []string{"read", "read_image", "ls", "find", "grep", "skill", "web_search", "web_fetch", "todo_write", "context_status", "get_goal", "schedule_list", "schedule_view", "job_list", "job_output", "session_search", "session_read"}},
		{Name: "coding", Description: "Edit files and run shell commands", Groups: []string{"files", "shell", "plan", "interaction", "skills", "todo", "context", "jobs", "lsp"}},
		{Name: "orchestration", Description: "Delegate bounded tasks to subagents, shared team board, and workflows", Groups: []string{"agents", "team", "workflow", "todo", "context", "jobs"}},
		{Name: "context", Description: "Inspect and compact the current model context", Groups: []string{"context"}},
		{Name: "team", Description: "Coordinate shared tasks across a Native agent tree", Groups: []string{"team"}},
		{Name: "workflow", Description: "Execute declarative multi-step agent and tool workflows", Groups: []string{"workflow"}},
		{Name: "knowledge", Description: "Read and update project knowledge", Groups: []string{"knowledge"}},
		{Name: "skills", Description: "Load workspace and user skill instructions", Groups: []string{"skills"}},
		{Name: "web", Description: "Search the web and fetch public web pages", Groups: []string{"web"}},
		{Name: "todo", Description: "Track session-level todo items", Groups: []string{"todo"}},
		{Name: "goals", Description: "Inspect and manage the session goal", Groups: []string{"goals"}},
		{Name: "schedule", Description: "Inspect and manage scheduled tasks", Groups: []string{"schedule"}},
		{Name: "jobs", Description: "Inspect and control background jobs", Groups: []string{"jobs"}},
		{Name: "sessions", Description: "Search, read, and message other sessions", Groups: []string{"sessions"}},
		{Name: "mcp", Description: "Tools from configured MCP servers", Groups: []string{"mcp"}},
	} {
		if err := r.RegisterToolSet(set); err != nil {
			// Startup invariant: the built-in tool set list is static and conflict-free.
			panic(err)
		}
	}
	return r
}

func (r *ToolRegistry) RegisterProvider(p ToolProvider) error {
	if p == nil {
		return errors.New("tool provider is nil")
	}
	name := strings.TrimSpace(p.Name())
	if name == "" {
		return errors.New("tool provider needs a name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.provider[name] {
		return fmt.Errorf("tool provider %q is already registered", name)
	}
	r.provider[name] = true
	r.providers = append(r.providers, toolRegistryProvider{name: name, p: p})
	return nil
}

func (r *ToolRegistry) RegisterToolSet(set ToolSet) error {
	if !presetSetName.MatchString(set.Name) {
		return fmt.Errorf("invalid tool set name %q", set.Name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sets[set.Name]; ok {
		return fmt.Errorf("tool set %q is already registered", set.Name)
	}
	set.Groups = append([]string(nil), set.Groups...)
	set.Tools = append([]string(nil), set.Tools...)
	r.sets[set.Name] = set
	r.setOrder = append(r.setOrder, set.Name)
	return nil
}

func (r *ToolRegistry) ToolSets() []ToolSetInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSetInfo, 0, len(r.setOrder))
	for _, name := range r.setOrder {
		set := r.sets[name]
		out = append(out, ToolSetInfo{Name: set.Name, Description: set.Description, Groups: append([]string(nil), set.Groups...), Tools: append([]string(nil), set.Tools...)})
	}
	slices.SortFunc(out, func(a, b ToolSetInfo) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (r *ToolRegistry) ToolSet(name string) (ToolSetInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	set, ok := r.sets[name]
	if !ok {
		return ToolSetInfo{}, false
	}
	return ToolSetInfo{Name: set.Name, Description: set.Description, Groups: append([]string(nil), set.Groups...), Tools: append([]string(nil), set.Tools...)}, true
}

func (r *ToolRegistry) Groups() []string { return append([]string(nil), standardToolGroups...) }

func (r *ToolRegistry) Catalog() ToolSetCatalog {
	return ToolSetCatalog{Sets: r.ToolSets(), Groups: r.Groups(), Tools: append([]ToolInfo(nil), builtinToolInfos...)}
}

func (r *ToolRegistry) ResolveSelection(selection ToolSelection) (ResolvedToolSelection, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := selection.ToolSets
	if len(names) == 0 {
		names = []string{"default"}
	}
	res := ResolvedToolSelection{Resolved: true, Groups: map[string]bool{}, Tools: map[string]bool{}, Exclude: map[string]bool{}}
	for _, name := range selection.ExcludeTools {
		res.Exclude[name] = true
	}
	for _, name := range names {
		set, ok := r.sets[name]
		if !ok {
			return ResolvedToolSelection{}, fmt.Errorf("unknown tool set %q", name)
		}
		if name == "default" {
			res.DefaultSet = true
			res.AllGroups = true
		}
		for _, group := range set.Groups {
			if group == "*" {
				res.AllGroups = true
			} else {
				res.Groups[group] = true
			}
		}
		for _, tool := range set.Tools {
			res.Tools[tool] = true
		}
	}
	return res, nil
}

type boundBinding struct {
	provider string
	binding  ToolBinding
}

type resolvedTool struct {
	provider string
	tool     Tool
}

type aggregateTools struct {
	mu        sync.RWMutex
	selection ResolvedToolSelection
	bindings  []boundBinding
	tools     map[string]resolvedTool
	order     []string
}

func (r *ToolRegistry) Build(ctx context.Context, build ToolBuild, selection ToolSelection) (app.NativeTools, error) {
	resolved, err := r.ResolveSelection(selection)
	if err != nil {
		return nil, err
	}
	build.Selected = resolved
	r.mu.RLock()
	providers := append([]toolRegistryProvider(nil), r.providers...)
	r.mu.RUnlock()
	var bindings []boundBinding
	closeBindings := func() {
		for _, bb := range bindings {
			if closer, ok := bb.binding.(io.Closer); ok {
				_ = closer.Close()
			}
		}
	}
	for _, entry := range providers {
		binding, err := entry.p.Build(ctx, build)
		if err != nil {
			closeBindings()
			return nil, fmt.Errorf("tool provider %s: %w", entry.name, err)
		}
		if binding == nil {
			continue
		}
		bindings = append(bindings, boundBinding{provider: entry.name, binding: binding})
	}
	aggregate := &aggregateTools{selection: resolved, bindings: bindings, tools: map[string]resolvedTool{}}
	if err := aggregate.refreshLocked(); err != nil {
		closeBindings()
		return nil, err
	}
	return aggregate, nil
}

func (a *aggregateTools) refreshLocked() error {
	all := map[string]resolvedTool{}
	var order []string
	for _, bb := range a.bindings {
		for _, tool := range bb.binding.Tools() {
			name := tool.Spec.Name
			if name == "" {
				return fmt.Errorf("tool provider %s returned a tool without a name", bb.provider)
			}
			if previous, ok := all[name]; ok {
				return fmt.Errorf("duplicate tool name %q from providers %q and %q", name, previous.provider, bb.provider)
			}
			all[name] = resolvedTool{provider: bb.provider, tool: tool}
			order = append(order, name)
		}
	}
	visible := map[string]resolvedTool{}
	visibleOrder := make([]string, 0, len(order))
	for _, name := range order {
		rt := all[name]
		if !a.selection.Allows(rt.tool.Group, name) {
			continue
		}
		visible[name] = rt
		visibleOrder = append(visibleOrder, name)
	}
	a.tools, a.order = visible, visibleOrder
	return nil
}

func (a *aggregateTools) Definitions() []domain.ModelTool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]domain.ModelTool, 0, len(a.order))
	for _, name := range a.order {
		spec := a.tools[name].tool.Spec
		spec.Parameters = append([]byte(nil), spec.Parameters...)
		out = append(out, spec)
	}
	return out
}

func (a *aggregateTools) NeedsApproval(call domain.ModelToolCall) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	rt, ok := a.tools[call.Name]
	if !ok {
		return true
	}
	if rt.tool.NeedsApproval == nil {
		return true
	}
	return rt.tool.NeedsApproval(call)
}

func (a *aggregateTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	rt, ok := a.tools[call.Name]
	if !ok {
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
	if rt.tool.Execute == nil {
		return "", fmt.Errorf("tool %q cannot execute", call.Name)
	}
	return rt.tool.Execute(ctx, call)
}

func (a *aggregateTools) ExecuteImage(ctx context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	rt, ok := a.tools[call.Name]
	if !ok {
		return "", domain.ModelImage{}, fmt.Errorf("unknown tool %q", call.Name)
	}
	if rt.tool.ExecuteImage != nil {
		return rt.tool.ExecuteImage(ctx, call)
	}
	if rt.tool.Execute == nil {
		return "", domain.ModelImage{}, fmt.Errorf("tool %q cannot execute", call.Name)
	}
	out, err := rt.tool.Execute(ctx, call)
	return out, domain.ModelImage{}, err
}

func (a *aggregateTools) ToolTimeout(call domain.ModelToolCall) time.Duration {
	a.mu.RLock()
	defer a.mu.RUnlock()
	rt, ok := a.tools[call.Name]
	if !ok {
		return 0
	}
	return rt.tool.Timeout
}

func (a *aggregateTools) Prepare(ctx context.Context) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var changed []string
	var failures []error
	for _, bb := range a.bindings {
		preparer, ok := bb.binding.(interface {
			Prepare(context.Context) ([]string, error)
		})
		if !ok {
			continue
		}
		names, err := preparer.Prepare(ctx)
		changed = append(changed, names...)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", bb.provider, err))
		}
	}
	if err := a.refreshLocked(); err != nil {
		failures = append(failures, err)
	}
	return changed, errors.Join(failures...)
}

func (a *aggregateTools) Close() error {
	a.mu.RLock()
	bindings := append([]boundBinding(nil), a.bindings...)
	a.mu.RUnlock()
	var failures []error
	for _, bb := range bindings {
		if closer, ok := bb.binding.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func (a *aggregateTools) ReadOnlyShell() app.NativeReadOnlyShell {
	a.mu.RLock()
	bindings := append([]boundBinding(nil), a.bindings...)
	a.mu.RUnlock()
	for _, bb := range bindings {
		shell, ok := bb.binding.(interface {
			ReadOnlyShell() app.NativeReadOnlyShell
		})
		if !ok {
			continue
		}
		if fn := shell.ReadOnlyShell(); fn != nil {
			return fn
		}
	}
	return nil
}

func (a *aggregateTools) DelegateNative(ctx context.Context, input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	a.mu.RLock()
	allowed := a.selection.Allows("agents", "spawn_agent")
	bindings := append([]boundBinding(nil), a.bindings...)
	a.mu.RUnlock()
	if !allowed {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	for _, bb := range bindings {
		delegator, ok := bb.binding.(interface {
			DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
		})
		if !ok {
			continue
		}
		snapshot, err := delegator.DelegateNative(ctx, input, title)
		if !errors.Is(err, app.ErrNativeDelegationUnavailable) {
			return snapshot, err
		}
	}
	return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
}

// LegacyBinding adapts an existing app.NativeTools implementation to the Tool
// API without changing its behaviour. names limits the exposed definitions
// when non-empty; groups maps a tool name to its group.
func LegacyBinding(base app.NativeTools, groups map[string]string, names []string) ToolBinding {
	allow := map[string]bool{}
	for _, name := range names {
		allow[name] = true
	}
	return &legacyBinding{base: base, groups: groups, names: allow}
}

type legacyBinding struct {
	base   app.NativeTools
	groups map[string]string
	names  map[string]bool
}

func (b *legacyBinding) Tools() []Tool {
	if b == nil || b.base == nil {
		return nil
	}
	imgExec, hasImg := b.base.(app.NativeImageExecutor)
	defs := b.base.Definitions()
	out := make([]Tool, 0, len(defs))
	for _, spec := range defs {
		if len(b.names) != 0 && !b.names[spec.Name] {
			continue
		}
		var execImage func(context.Context, domain.ModelToolCall) (string, domain.ModelImage, error)
		if hasImg {
			execImage = imgExec.ExecuteImage
		}
		out = append(out, Tool{
			Spec:          spec,
			Group:         b.groups[spec.Name],
			NeedsApproval: b.base.NeedsApproval,
			Execute:       b.base.Execute,
			ExecuteImage:  execImage,
		})
	}
	return out
}

func (b *legacyBinding) Prepare(ctx context.Context) ([]string, error) {
	if preparer, ok := b.base.(interface {
		Prepare(context.Context) ([]string, error)
	}); ok {
		return preparer.Prepare(ctx)
	}
	return nil, nil
}

func (b *legacyBinding) Close() error {
	if closer, ok := b.base.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func (b *legacyBinding) ReadOnlyShell() app.NativeReadOnlyShell {
	if shell, ok := b.base.(interface {
		ReadOnlyShell() app.NativeReadOnlyShell
	}); ok {
		return shell.ReadOnlyShell()
	}
	if shell, ok := b.base.(interface {
		ExecuteReadOnlyShell(context.Context, domain.ModelToolCall) (string, error)
	}); ok {
		return shell.ExecuteReadOnlyShell
	}
	return nil
}

func (b *legacyBinding) DelegateNative(ctx context.Context, input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	if delegator, ok := b.base.(interface {
		DelegateNative(context.Context, app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
	}); ok {
		return delegator.DelegateNative(ctx, input, title)
	}
	return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
}
