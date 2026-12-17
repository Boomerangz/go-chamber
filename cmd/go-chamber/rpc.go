package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/headless"
	"github.com/igorzygin/go-chamber/internal/adapters/jsonrpc"
	"github.com/igorzygin/go-chamber/internal/adapters/sdk"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func runRPCCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("go-chamber rpc", flag.ContinueOnError)
	fl.SetOutput(stderr)
	opts := defaultRuntimeOptions()
	registerRuntimeFlags(fl, &opts)

	if err := fl.Parse(args); err != nil {
		return headless.ExitInvalidArgs
	}
	if fl.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "go-chamber: rpc does not accept positional arguments")
		return headless.ExitInvalidArgs
	}

	c, err := buildCore(ctx, opts, nil, stderr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
		return headless.ExitLockOrStart
	}
	defer func() { _ = c.Close() }()

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()

	srv := sdk.NewServer(c.Manager, c.Events, sdk.Options{
		Version:    c.Version,
		OnShutdown: cancelServe,
	})
	defer srv.Close()

	peer := jsonrpc.NewPeer(stdin, stdout, srv.Handle).WithLogger(func(msg string) {
		_, _ = fmt.Fprintln(stderr, msg)
	})
	srv.AttachPeer(peer)

	err = peer.Serve(serveCtx)
	if ctx.Err() != nil {
		if snaps, lerr := c.Manager.ListSessions(context.Background()); lerr == nil {
			for _, s := range snaps {
				if s.Status == domain.StatusRunning {
					ictx, icancel := context.WithTimeout(context.Background(), 2*time.Second)
					_ = c.Manager.Interrupt(ictx, s.ID)
					icancel()
				}
			}
		}
		return headless.ExitCancelled
	}
	if err != nil && serveCtx.Err() == nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: rpc: %v\n", err)
		return headless.ExitError
	}
	return headless.ExitOK
}
