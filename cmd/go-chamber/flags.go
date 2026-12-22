package main

import (
	"flag"
	"os"
	"path/filepath"
	"time"
)

type runtimeOptions struct {
	DataDir             string
	NativeMCP           string
	NativeAuthPath      string
	NativeCodexURL      string
	NativeRouterURL     string
	NativeRouterKey     string
	NativeGoalAuditor   string
	NativeReadOnlyShell bool
	CodexIdleTimeout    time.Duration
	IdleTimeout         time.Duration
	NoClaude            bool
	NoOpenCode          bool
	NoAntigravity       bool
}

func defaultRuntimeOptions() runtimeOptions {
	home, _ := os.UserHomeDir()
	return runtimeOptions{
		DataDir:          filepath.Join(home, ".go-chamber"),
		CodexIdleTimeout: 2 * time.Minute,
		IdleTimeout:      15 * time.Minute,
	}
}

func registerRuntimeFlags(fl *flag.FlagSet, opts *runtimeOptions) {
	fl.StringVar(&opts.DataDir, "data", opts.DataDir, "data directory")
	fl.StringVar(&opts.NativeMCP, "native-mcp", opts.NativeMCP, "JSON file with explicitly configured native MCP servers")
	fl.StringVar(&opts.NativeAuthPath, "native-codex-auth", opts.NativeAuthPath, "native Codex OAuth file; defaults to data/native/codex.json")
	fl.StringVar(&opts.NativeCodexURL, "native-codex-url", opts.NativeCodexURL, "native Codex endpoint override")
	fl.StringVar(&opts.NativeRouterURL, "native-openrouter-url", opts.NativeRouterURL, "OpenRouter compatible endpoint override")
	fl.BoolVar(&opts.NativeReadOnlyShell, "native-read-only-shell", opts.NativeReadOnlyShell, "enable the experimental macOS sandbox for Native read-only shell commands")
	fl.StringVar(&opts.NativeGoalAuditor, "native-goal-auditor", opts.NativeGoalAuditor, "provider:model that audits /goal progress; defaults to the session's model")
	fl.StringVar(&opts.NativeRouterKey, "native-openrouter-key-file", opts.NativeRouterKey, "OpenRouter key file (otherwise OPENROUTER_API_KEY)")
	fl.DurationVar(&opts.CodexIdleTimeout, "codex-idle-timeout", opts.CodexIdleTimeout, "unload idle Codex threads after this long (0 keeps them)")
	fl.DurationVar(&opts.IdleTimeout, "idle-timeout", opts.IdleTimeout, "close idle Claude and Antigravity processes after this long (0 keeps them)")
	fl.BoolVar(&opts.NoClaude, "no-claude", opts.NoClaude, "disable the Claude agent: its processes are never started")
	fl.BoolVar(&opts.NoOpenCode, "no-opencode", opts.NoOpenCode, "disable the OpenCode agent: its server is never started")
	fl.BoolVar(&opts.NoAntigravity, "no-antigravity", opts.NoAntigravity, "disable the Antigravity agent: its processes are never started")
}
