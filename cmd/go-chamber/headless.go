package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/headless"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const maxHeadlessPromptBytes = 4 << 20

func runHeadlessCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("go-chamber run", flag.ContinueOnError)
	fl.SetOutput(stderr)
	opts := defaultRuntimeOptions()
	registerRuntimeFlags(fl, &opts)

	var agentStr, cwd, sessionID, model, effort, preset, permMode, output, reqPolicy string
	var stepLimit int
	var timeout time.Duration
	fl.StringVar(&agentStr, "agent", "", "agent kind (claude, codex, opencode, antigravity, native)")
	fl.StringVar(&cwd, "cwd", "", "working directory for a new session")
	fl.StringVar(&sessionID, "session", "", "resume an existing session ID")
	fl.StringVar(&model, "model", "", "model override")
	fl.StringVar(&effort, "effort", "", "reasoning effort override")
	fl.StringVar(&preset, "preset", "", "agent preset ID")
	fl.IntVar(&stepLimit, "step-limit", 0, "native turn step limit override")
	fl.StringVar(&permMode, "permission-mode", "", "permission mode override")
	fl.StringVar(&output, "output", "text", "output format: text, json, or stream")
	fl.StringVar(&reqPolicy, "request-policy", "fail", "permission/question policy: fail or deny")
	fl.DurationVar(&timeout, "timeout", 0, "turn timeout (0 for none)")

	if err := fl.Parse(args); err != nil {
		return headless.ExitInvalidArgs
	}
	if fl.NArg() > 1 {
		_, _ = fmt.Fprintln(stderr, "go-chamber: expected at most one prompt argument")
		return headless.ExitInvalidArgs
	}

	var prompt string
	if fl.NArg() == 1 && fl.Arg(0) != "-" {
		prompt = fl.Arg(0)
	} else {
		if fl.NArg() == 0 {
			if f, ok := stdin.(*os.File); ok {
				if info, statErr := f.Stat(); statErr == nil && (info.Mode()&os.ModeCharDevice) != 0 {
					_, _ = fmt.Fprintln(stderr, "go-chamber: prompt is required (pass argument or pipe stdin)")
					return headless.ExitInvalidArgs
				}
			}
		}
		raw, err := io.ReadAll(io.LimitReader(stdin, maxHeadlessPromptBytes+1))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: read prompt: %v\n", err)
			return headless.ExitInvalidArgs
		}
		if len(raw) > maxHeadlessPromptBytes {
			_, _ = fmt.Fprintln(stderr, "go-chamber: prompt exceeds 4 MiB limit")
			return headless.ExitInvalidArgs
		}
		prompt = string(raw)
	}
	if strings.TrimSpace(prompt) == "" {
		_, _ = fmt.Fprintln(stderr, "go-chamber: prompt is required")
		return headless.ExitInvalidArgs
	}

	if sessionID == "" && cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return headless.ExitInvalidArgs
		}
		cwd = wd
	}
	if cwd != "" {
		abs, err := filepath.Abs(cwd)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return headless.ExitInvalidArgs
		}
		cwd = abs
	}

	c, err := buildCore(ctx, opts, nil, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
		return headless.ExitLockOrStart
	}
	defer func() { _ = c.Close() }()

	return headless.Run(ctx, c.Manager, c.Events, headless.Options{
		SessionID:      domain.SessionID(sessionID),
		Agent:          domain.AgentKind(agentStr),
		Cwd:            cwd,
		Model:          model,
		Effort:         effort,
		Preset:         preset,
		StepLimit:      stepLimit,
		PermissionMode: permMode,
		Prompt:         prompt,
		Output:         output,
		RequestPolicy:  reqPolicy,
		Timeout:        timeout,
	}, stdout, stderr)
}
