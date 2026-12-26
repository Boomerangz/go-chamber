package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/nativecore"
)

const (
	initializeTimeout = 20 * time.Second
	requestTimeout    = 45 * time.Second
	shutdownTimeout   = 5 * time.Second
	exitGracePeriod   = 2 * time.Second
	pipeDrainGrace    = 200 * time.Millisecond
)

type instance struct {
	server    nativecore.LSPServer
	workspace string
	wsURI     string

	cmd       *exec.Cmd
	conn      *connection
	stdinW    *os.File
	stdoutR   *os.File
	stderrR   *os.File
	stderr    *ringTail
	stderrWG  sync.WaitGroup
	waitMu    sync.Mutex
	reaped    bool
	waitDone  chan error
	caps      serverCapabilities
	queue     chan struct{}
	closeOnce sync.Once
	closed    chan struct{}
}

func startInstance(ctx context.Context, srv nativecore.LSPServer, workspace string) (*instance, error) {
	env := os.Environ()
	secrets := make([]string, 0, len(srv.Env))
	for childVar, hostVar := range srv.Env {
		val, ok := os.LookupEnv(hostVar)
		if !ok {
			return nil, &app.LspError{Code: app.LspErrSpawnFailed, Message: fmt.Sprintf("host environment variable %q for LSP server %q is not set", hostVar, srv.Name)}
		}
		env = append(env, childVar+"="+val)
		if val != "" {
			secrets = append(secrets, val)
		}
	}

	// Own all stdio pipes explicitly with os.Pipe so cmd.Wait() never races
	// with concurrent stdout/stderr reads.
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, &app.LspError{Code: app.LspErrSpawnFailed, Message: fmt.Sprintf("stdin pipe: %v", err)}
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, &app.LspError{Code: app.LspErrSpawnFailed, Message: fmt.Sprintf("stdout pipe: %v", err)}
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, &app.LspError{Code: app.LspErrSpawnFailed, Message: fmt.Sprintf("stderr pipe: %v", err)}
	}

	cmd := exec.Command(srv.Command, srv.Args...)
	cmd.Dir = workspace
	cmd.Env = env
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, &app.LspError{Code: app.LspErrSpawnFailed, Message: fmt.Sprintf("start %q: %v", srv.Command, err)}
	}
	// Close child ends in the parent so EOF propagates cleanly on exit.
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	inst := &instance{
		server:    srv,
		workspace: workspace,
		wsURI:     pathToFileURI(workspace),
		cmd:       cmd,
		stdinW:    stdinW,
		stdoutR:   stdoutR,
		stderrR:   stderrR,
		stderr:    &ringTail{secrets: secrets},
		waitDone:  make(chan error, 1),
		queue:     make(chan struct{}, 1),
		closed:    make(chan struct{}),
	}
	inst.stderrWG.Add(1)
	go func() {
		defer inst.stderrWG.Done()
		_, _ = io.Copy(inst.stderr, stderrR)
	}()
	go func() {
		err := cmd.Wait()
		inst.waitMu.Lock()
		inst.reaped = true
		inst.waitMu.Unlock()
		inst.waitDone <- err
	}()
	inst.conn = newConnection(stdinW, stdoutR, nil)

	initParams := map[string]any{
		"processId":  os.Getpid(),
		"clientInfo": map[string]any{"name": "dsx", "version": "1"},
		"rootUri":    inst.wsURI,
		"workspaceFolders": []map[string]any{
			{"uri": inst.wsURI, "name": "workspace"},
		},
		"initializationOptions": nil,
		"capabilities": map[string]any{
			"general": map[string]any{
				"positionEncodings": []string{"utf-16"},
			},
			"workspace": map[string]any{
				"workspaceFolders": true,
				"configuration":    true,
			},
			"textDocument": map[string]any{
				"synchronization": map[string]any{"dynamicRegistration": false},
				"hover":           map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"definition":      map[string]any{"linkSupport": true},
				"implementation":  map[string]any{"linkSupport": true},
				"references":      map[string]any{},
			},
		},
	}
	rawInit, err := inst.conn.call(ctx, "initialize", initParams, initializeTimeout)
	if err != nil {
		err = inst.annotateExitError(err)
		inst.Close()
		return nil, err
	}
	caps, err := parseInitializeResult(rawInit)
	if err != nil {
		inst.Close()
		return nil, err
	}
	inst.caps = caps
	if err := inst.conn.notify("initialized", map[string]any{}); err != nil {
		err = inst.annotateExitError(err)
		inst.Close()
		return nil, err
	}
	return inst, nil
}

func (inst *instance) isDead() bool {
	select {
	case <-inst.closed:
		return true
	default:
		return inst.conn.isDead()
	}
}

func (inst *instance) annotateExitError(err error) error {
	var lerr *app.LspError
	if errors.As(err, &lerr) && lerr.Code == app.LspErrServerExited {
		if tail := inst.stderr.String(); tail != "" {
			return &app.LspError{Code: lerr.Code, Message: lerr.Message + "; stderr: " + tail}
		}
	}
	return err
}

func (inst *instance) query(ctx context.Context, q app.LspQuery, languageID string) (app.LspResult, error) {
	// Ctx-aware single-flight queue per instance.
	select {
	case inst.queue <- struct{}{}:
	case <-inst.closed:
		return app.LspResult{}, &app.LspError{Code: app.LspErrServerExited, Message: "LSP server instance closed"}
	case <-ctx.Done():
		return app.LspResult{}, ctx.Err()
	}
	defer func() { <-inst.queue }()

	if inst.isDead() {
		return app.LspResult{}, &app.LspError{Code: app.LspErrServerExited, Message: "LSP server is no longer running"}
	}
	if !inst.caps.supports(q.Operation) {
		return app.LspResult{}, &app.LspError{Code: app.LspErrUnsupportedOperation, Message: fmt.Sprintf("server %q does not support %s or transient open/close", inst.server.Name, q.Operation)}
	}
	absPath, text, err := readWorkspaceSource(inst.workspace, q.FilePath)
	if err != nil {
		return app.LspResult{}, err
	}
	docURI := pathToFileURI(absPath)

	if err := inst.conn.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri":        docURI,
			"languageId": languageID,
			"version":    1,
			"text":       text,
		},
	}); err != nil {
		return app.LspResult{}, inst.annotateExitError(err)
	}
	defer func() {
		if !inst.isDead() {
			if closeErr := inst.conn.notify("textDocument/didClose", map[string]any{
				"textDocument": map[string]any{"uri": docURI},
			}); closeErr != nil {
				inst.Close()
			}
		}
	}()

	pos := map[string]any{"line": q.Position.Line, "character": q.Position.Character}
	var method string
	params := map[string]any{
		"textDocument": map[string]any{"uri": docURI},
		"position":     pos,
	}
	switch q.Operation {
	case app.LspGoToDefinition:
		method = "textDocument/definition"
	case app.LspFindReferences:
		method = "textDocument/references"
		params["context"] = map[string]any{"includeDeclaration": true}
	case app.LspGoToImplementation:
		method = "textDocument/implementation"
	case app.LspHover:
		method = "textDocument/hover"
	default:
		return app.LspResult{}, &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("unknown LSP operation %q", q.Operation)}
	}

	raw, err := inst.conn.call(ctx, method, params, requestTimeout)
	if err != nil {
		return app.LspResult{}, inst.annotateExitError(err)
	}

	if q.Operation == app.LspHover {
		hover, parseErr := parseHoverResult(raw)
		if parseErr != nil {
			return app.LspResult{}, parseErr
		}
		return app.LspResult{Kind: app.LspResultHover, Hover: hover, WorkspaceURI: inst.wsURI}, nil
	}
	locs, parseErr := parseLocationsResult(raw)
	if parseErr != nil {
		return app.LspResult{}, parseErr
	}
	return app.LspResult{Kind: app.LspResultLocations, Locations: locs, WorkspaceURI: inst.wsURI}, nil
}

func (inst *instance) Close() {
	inst.closeOnce.Do(func() {
		close(inst.closed)
		// Run best-effort graceful shutdown in a bounded goroutine so a stuck
		// writeMu / full stdin pipe can never deadlock Close().
		if !inst.conn.isDead() {
			shutDone := make(chan struct{})
			go func() {
				defer close(shutDone)
				shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				_, _ = inst.conn.call(shutCtx, "shutdown", nil, shutdownTimeout)
				_ = inst.conn.notify("exit", nil)
			}()
			t := time.NewTimer(shutdownTimeout)
			select {
			case <-shutDone:
			case <-t.C:
			}
			t.Stop()
		}
		_ = inst.stdinW.Close()

		waitExited := func(d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-inst.waitDone:
				return true
			case <-t.C:
				return false
			}
		}
		pid := 0
		if inst.cmd.Process != nil {
			pid = inst.cmd.Process.Pid
		}
		killGroup := func(sig syscall.Signal) {
			inst.waitMu.Lock()
			alreadyReaped := inst.reaped
			inst.waitMu.Unlock()
			if alreadyReaped || pid <= 1 {
				return
			}
			_ = procgroup.KillPID(pid, sig)
		}
		if !waitExited(exitGracePeriod) && pid > 1 {
			killGroup(syscall.SIGTERM)
			if !waitExited(500 * time.Millisecond) {
				killGroup(syscall.SIGKILL)
				<-inst.waitDone
			}
		}
		// Ensure grandchildren in the same process group cannot keep stdout/stderr
		// open forever even if the main server process already exited.
		pipesDone := make(chan struct{})
		go func() {
			<-inst.conn.done
			inst.stderrWG.Wait()
			close(pipesDone)
		}()
		drainTimer := time.NewTimer(pipeDrainGrace)
		select {
		case <-pipesDone:
			drainTimer.Stop()
		case <-drainTimer.C:
			killGroup(syscall.SIGKILL)
			_ = inst.stdoutR.Close()
			_ = inst.stderrR.Close()
			<-pipesDone
		}
		_ = inst.stdoutR.Close()
		_ = inst.stderrR.Close()
	})
}
