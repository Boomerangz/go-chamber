package app

// Extensions is the composition facade passed from cmd to the Native factory
// and the Completer. Registries are populated in the composition root (or by
// adapters registering providers), not loaded as dynamic plugins.
type Extensions struct {
	Tools    *ToolRegistry
	Hooks    *HookRunner
	Commands *CommandRegistry
	Presets  *AgentPresets
}

func NewExtensions() *Extensions {
	return &Extensions{Tools: NewToolRegistry(), Hooks: NewHookRunner(), Commands: NewCommandRegistry()}
}
