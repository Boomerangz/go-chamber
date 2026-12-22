package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/igorzygin/go-chamber/internal/adapters/acp"
	"github.com/igorzygin/go-chamber/internal/adapters/headless"
	"github.com/igorzygin/go-chamber/internal/adapters/jsonrpc"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func runACPCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("go-chamber acp", flag.ContinueOnError)
	fl.SetOutput(stderr)
	opts := defaultRuntimeOptions()
	registerRuntimeFlags(fl, &opts)

	var agentStr, model, effort, permMode string
	fl.StringVar(&agentStr, "agent", string(domain.AgentNative), "default agent for session/new (native, claude, codex, opencode, antigravity)")
	fl.StringVar(&model, "model", "", "default model for session/new")
	fl.StringVar(&effort, "effort", "", "default effort for session/new")
	fl.StringVar(&permMode, "permission-mode", "", "default permission mode for session/new")

	if err := fl.Parse(args); err != nil {
		return headless.ExitInvalidArgs
	}
	if fl.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "go-chamber: acp does not accept positional arguments")
		return headless.ExitInvalidArgs
	}
	agent := domain.AgentKind(agentStr)
	if !agent.Valid() {
		_, _ = fmt.Fprintf(stderr, "go-chamber: invalid agent %q\n", agentStr)
		return headless.ExitInvalidArgs
	}
	if permMode != "" && !domain.AcceptsPermissionMode(agent, permMode) {
		_, _ = fmt.Fprintf(stderr, "go-chamber: invalid permission mode %q\n", permMode)
		return headless.ExitInvalidArgs
	}

	c, err := buildCore(ctx, opts, nil, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
		return headless.ExitLockOrStart
	}
	defer func() { _ = c.Close() }()

	srv := acp.NewServer(c.Manager, c.Events, acp.Options{
		Version:        c.Version,
		DefaultAgent:   agent,
		Model:          model,
		Effort:         effort,
		PermissionMode: permMode,
	})
	peer := jsonrpc.NewPeer(stdin, stdout, srv.Handle).WithLogger(func(msg string) {
		_, _ = fmt.Fprintln(stderr, msg)
	})
	srv.AttachPeer(peer)

	err = peer.Serve(ctx)
	srv.CancelAll(context.Background())
	if ctx.Err() != nil {
		return headless.ExitCancelled
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: acp: %v\n", err)
		return headless.ExitError
	}
	return headless.ExitOK
}
