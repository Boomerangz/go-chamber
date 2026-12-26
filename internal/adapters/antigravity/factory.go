package antigravity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const (
	modelCatalogTTL  = 15 * time.Minute
	maxGrantSessions = 256
)

var defaultCommands = []app.Command{
	{Name: "goal", Description: "Run until the specified goal is completely finished.", Insert: "/goal"},
	{Name: "compact", Description: "Compact the conversation now (summarize history to free up the context window).", Insert: "/compact"},
	{Name: "plan", Description: "Plan carefully before executing a task.", Insert: "/plan"},
	{Name: "grill-me", Description: "Interview me to align on a plan.", Insert: "/grill-me"},
	{Name: "teamwork", Description: "Invoke a team of agents to autonomously tackle large projects.", Insert: "/teamwork"},
	{Name: "boost", Description: "Invoke the Boost multi-agent orchestrator for complex tasks.", Insert: "/boost"},
	{Name: "usage", Description: "Show session token usage and account quota.", Insert: "/usage"},
}

type modelFlight struct {
	done   chan struct{}
	models []app.ModelInfo
	err    error
}

// Factory launches `agy acp` sessions and serves Antigravity models, quotas,
// account status, and slash commands.
type Factory struct {
	// Binary overrides the CLI binary path; defaults to looking up "agy" on PATH.
	Binary string
	// ExtraArgs are prepended before subcommands when non-empty.
	ExtraArgs []string
	// Env appends environment variables to spawned CLI processes.
	Env []string
	// EnvSource returns dynamically configured environment variables at spawn time.
	EnvSource func() []string
	// Now overrides the clock in tests.
	Now func() time.Time

	mu           sync.Mutex
	cachedModels []app.ModelInfo
	modelsAt     time.Time
	cachedPlan   string
	cachedCmds   []app.Command
	grants       map[string]map[string]bool
	grantOrder   []string

	fetchMu sync.Mutex
	flight  *modelFlight
}

func (f *Factory) now() time.Time {
	if f != nil && f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *Factory) binaryPath() (string, bool) {
	name := "agy"
	if f != nil && f.Binary != "" {
		name = f.Binary
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	return path, true
}

func (f *Factory) environ() []string {
	if f == nil {
		return nil
	}
	var dynamic []string
	if f.EnvSource != nil {
		dynamic = f.EnvSource()
	}
	if len(f.Env) == 0 && len(dynamic) == 0 {
		return nil
	}
	return append(append(os.Environ(), f.Env...), dynamic...)
}

// InvalidateEnv clears cached models and subscription plan metadata so updated
// environment variables take effect immediately.
func (f *Factory) InvalidateEnv() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.cachedModels = nil
	f.modelsAt = time.Time{}
	f.cachedPlan = ""
	f.mu.Unlock()
}

func (f *Factory) command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	fullArgs := append(append([]string(nil), f.ExtraArgs...), args...)
	cmd := exec.CommandContext(ctx, bin, fullArgs...)
	if env := f.environ(); len(env) > 0 {
		cmd.Env = env
	}
	return cmd
}

func (f *Factory) Start(ctx context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	bin, ok := f.binaryPath()
	if !ok {
		return nil, domain.CLIMissing(domain.AgentAntigravity)
	}

	fullArgs := append(append([]string(nil), f.ExtraArgs...), "acp")
	if req.PermissionMode == "full-access" {
		fullArgs = append(fullArgs, "--dangerously-skip-permissions")
	}
	cmd := exec.Command(bin, fullArgs...)
	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	}
	if env := f.environ(); len(env) > 0 {
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stdout = stdoutW
	stderr := &boundedStderr{}
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, fmt.Errorf("start agy acp: %w", err)
	}
	// Close child end in the parent so EOF propagates cleanly on exit.
	_ = stdoutW.Close()

	rt := &Runtime{
		factory:      f,
		fullAccess:   req.PermissionMode == "full-access",
		session:      req.SessionID,
		cmd:          cmd,
		stdin:        stdin,
		stdoutR:      stdoutR,
		stderr:       stderr,
		mapper:       newMapper(req.SessionID),
		events:       make(chan domain.Event, 128),
		pendingPerms: map[domain.RequestID]*pendingPerm{},
		stopCh:       make(chan struct{}),
		waitDone:     make(chan error, 1),
		procDone:     make(chan struct{}),
		eventsClosed: make(chan struct{}),
	}
	conn := newACPConn(stdoutR, stdin, rt.handleNotification, rt.handleRequest)
	rt.conn = conn

	go func() {
		err := cmd.Wait()
		rt.waitMu.Lock()
		rt.reaped = true
		rt.waitMu.Unlock()
		rt.waitDone <- err
	}()
	go func() {
		if err := conn.Serve(context.Background()); err != nil {
			_ = stdin.Close()
			_ = stdoutR.Close()
			rt.waitMu.Lock()
			if !rt.reaped && cmd.Process != nil {
				_ = procgroup.Kill(cmd.Process, syscall.SIGKILL)
			}
			rt.waitMu.Unlock()
		}
		<-rt.waitDone
		_ = stdoutR.Close()
		close(rt.procDone)
	}()
	go rt.supervise()

	abortStart := func(cause error) (app.AgentRuntime, error) {
		_ = rt.Close()
		if tail := stderr.String(); tail != "" {
			return nil, fmt.Errorf("%w: %s", cause, tail)
		}
		return nil, cause
	}

	initCtx, initCancel := context.WithTimeout(ctx, 30*time.Second)
	defer initCancel()

	var initRes initResult
	if err := conn.Call(initCtx, "initialize", initParams{
		ProtocolVersion: acpProtocolVersion,
		ClientInfo:      clientInfo{Name: "dsx", Version: "1.0"},
		ClientCapabilities: map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
	}, &initRes); err != nil {
		return abortStart(fmt.Errorf("agy acp initialize: %w", err))
	}

	cwd := req.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	var sessRes sessionResult
	switch {
	case req.NativeID != "" && req.Fork:
		rt.loading.Store(true)
		err := conn.Call(initCtx, "session/fork", sessionForkParams{
			SessionID: req.NativeID,
			Cwd:       cwd,
		}, &sessRes)
		rt.loading.Store(false)
		if err != nil {
			return abortStart(fmt.Errorf("agy acp session/fork: %w", err))
		}
	case req.NativeID != "":
		rt.setNativeID(req.NativeID)
		rt.loading.Store(true)
		err := conn.Call(initCtx, "session/load", sessionLoadParams{
			SessionID:  req.NativeID,
			Cwd:        cwd,
			MCPServers: []any{},
		}, &sessRes)
		rt.loading.Store(false)
		if err != nil {
			return abortStart(fmt.Errorf("agy acp session/load: %w", err))
		}
		if sessRes.SessionID == "" {
			sessRes.SessionID = req.NativeID
		}
	default:
		if err := conn.Call(initCtx, "session/new", sessionNewParams{
			Cwd:        cwd,
			MCPServers: []any{},
		}, &sessRes); err != nil {
			return abortStart(fmt.Errorf("agy acp session/new: %w", err))
		}
	}

	if sessRes.SessionID == "" {
		return abortStart(fmt.Errorf("agy acp returned empty sessionId"))
	}
	rt.setNativeID(sessRes.SessionID)
	f.cacheFromSession(sessRes)

	if req.Model != "" || req.Effort != "" {
		if err := rt.SetModel(initCtx, req.Model, req.Effort); err != nil {
			return abortStart(fmt.Errorf("agy acp set model: %w", err))
		}
	}
	if req.PermissionMode == "full-access" {
		if err := conn.Call(initCtx, "session/set_config_option", setConfigParams{
			SessionID: rt.NativeID(), ConfigID: "mode", Value: "default",
		}, &setConfigResult{}); err != nil {
			return abortStart(fmt.Errorf("agy acp set mode: %w", err))
		}
	} else if req.PermissionMode != "" {
		if err := rt.SetPermissionMode(initCtx, req.PermissionMode); err != nil {
			return abortStart(fmt.Errorf("agy acp set mode: %w", err))
		}
	}

	return rt, nil
}

func (f *Factory) Models(ctx context.Context, _ domain.AgentKind) ([]app.ModelInfo, error) {
	f.mu.Lock()
	if len(f.cachedModels) > 0 && f.now().Sub(f.modelsAt) < modelCatalogTTL {
		out := cloneModels(f.cachedModels, false)
		f.mu.Unlock()
		return out, nil
	}
	f.mu.Unlock()
	return f.fetchModels(ctx, false)
}

func (f *Factory) RefreshModels(ctx context.Context, _ domain.AgentKind) ([]app.ModelInfo, error) {
	return f.fetchModels(ctx, true)
}

func (f *Factory) fetchModels(ctx context.Context, force bool) ([]app.ModelInfo, error) {
	f.fetchMu.Lock()
	if !force {
		f.mu.Lock()
		if len(f.cachedModels) > 0 && f.now().Sub(f.modelsAt) < modelCatalogTTL {
			out := cloneModels(f.cachedModels, false)
			f.mu.Unlock()
			f.fetchMu.Unlock()
			return out, nil
		}
		f.mu.Unlock()
	}
	if fl := f.flight; fl != nil {
		f.fetchMu.Unlock()
		select {
		case <-fl.done:
			if fl.err != nil {
				return nil, fl.err
			}
			stale := len(fl.models) > 0 && fl.models[0].Stale
			return cloneModels(fl.models, stale), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fl := &modelFlight{done: make(chan struct{})}
	f.flight = fl
	f.fetchMu.Unlock()

	defer func() {
		f.fetchMu.Lock()
		f.flight = nil
		close(fl.done)
		f.fetchMu.Unlock()
	}()

	bin, ok := f.binaryPath()
	if !ok {
		fl.err = domain.CLIMissing(domain.AgentAntigravity)
		return nil, fl.err
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	out, err := f.command(callCtx, bin, "models").Output()
	now := f.now()
	if err == nil {
		if models := parseModelsCLI(string(out), now); len(models) > 0 {
			f.mu.Lock()
			f.cachedModels = models
			f.modelsAt = now
			f.mu.Unlock()
			fl.models = cloneModels(models, false)
			return cloneModels(models, false), nil
		}
		err = fmt.Errorf("agy models returned no models")
	}

	f.mu.Lock()
	if len(f.cachedModels) > 0 {
		stale := cloneModels(f.cachedModels, true)
		f.mu.Unlock()
		fl.models = stale
		return cloneModels(stale, true), nil
	}
	f.mu.Unlock()

	fl.err = fmt.Errorf("fetch agy models: %w", err)
	return nil, fl.err
}

func (f *Factory) RateLimits(ctx context.Context, _ domain.AgentKind) (domain.QuotaSnapshot, error) {
	bin, ok := f.binaryPath()
	if !ok {
		return domain.QuotaSnapshot{}, domain.CLIMissing(domain.AgentAntigravity)
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	out, err := f.command(callCtx, bin, "usage", "--json").Output()
	if err != nil {
		return domain.QuotaSnapshot{}, fmt.Errorf("agy usage: %w", err)
	}
	snap, err := parseUsageJSON(out, f.now())
	if err != nil {
		return domain.QuotaSnapshot{}, err
	}
	f.mu.Lock()
	if snap.Plan == "" && f.cachedPlan != "" {
		snap.Plan = f.cachedPlan
	}
	f.mu.Unlock()
	return snap, nil
}

func (f *Factory) Account(ctx context.Context, _ domain.AgentKind) (app.AccountInfo, error) {
	bin, ok := f.binaryPath()
	if !ok {
		return app.AccountInfo{Agent: domain.AgentAntigravity, CLIMissing: true}, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	out, err := f.command(callCtx, bin, "usage", "--json").Output()
	if err != nil {
		return app.AccountInfo{Agent: domain.AgentAntigravity, LoggedIn: false, AuthMode: "cli"}, nil
	}
	if _, err := parseUsageJSON(out, f.now()); err != nil {
		return app.AccountInfo{Agent: domain.AgentAntigravity, LoggedIn: false, AuthMode: "cli"}, nil
	}
	f.mu.Lock()
	plan := f.cachedPlan
	f.mu.Unlock()
	return app.AccountInfo{
		Agent:    domain.AgentAntigravity,
		LoggedIn: true,
		AuthMode: "cli",
		Plan:     plan,
	}, nil
}

func (f *Factory) StartLogin(_ context.Context, _ domain.AgentKind) (app.LoginChallenge, error) {
	return app.LoginChallenge{}, app.ErrAccountsUnsupported
}

func (f *Factory) Commands(_ context.Context, _ domain.AgentKind, _ string) ([]app.Command, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cachedCmds) > 0 {
		return append([]app.Command(nil), f.cachedCmds...), nil
	}
	return append([]app.Command(nil), defaultCommands...), nil
}

func (f *Factory) cacheFromSession(res sessionResult) {
	now := f.now()
	models := parseModelsFromSession(res, now)
	plan := res.planName()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(models) > 0 {
		f.cachedModels = models
		f.modelsAt = now
	}
	if plan != "" {
		f.cachedPlan = plan
	}
}

func (f *Factory) cacheCommands(cmds []app.Command) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cachedCmds = append([]app.Command(nil), cmds...)
}

func (f *Factory) rememberGrant(nativeID, key string) {
	if nativeID == "" || key == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.grants == nil {
		f.grants = map[string]map[string]bool{}
	}
	if f.grants[nativeID] == nil {
		if len(f.grantOrder) >= maxGrantSessions {
			evict := f.grantOrder[0]
			f.grantOrder = f.grantOrder[1:]
			delete(f.grants, evict)
		}
		f.grants[nativeID] = map[string]bool{}
		f.grantOrder = append(f.grantOrder, nativeID)
	}
	f.grants[nativeID][key] = true
}

func (f *Factory) hasGrant(nativeID, key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.grants[nativeID][key]
}

func cloneModels(in []app.ModelInfo, stale bool) []app.ModelInfo {
	out := make([]app.ModelInfo, len(in))
	for i, m := range in {
		m.Stale = stale
		m.Efforts = append([]string(nil), m.Efforts...)
		if m.Images != nil {
			v := *m.Images
			m.Images = &v
		}
		out[i] = m
	}
	return out
}

var _ app.RuntimeFactory = (*Factory)(nil)
var _ app.ModelCatalog = (*Factory)(nil)
var _ app.RefreshableModelCatalog = (*Factory)(nil)
var _ app.QuotaProvider = (*Factory)(nil)
var _ app.AccountManager = (*Factory)(nil)
var _ app.CommandCatalog = (*Factory)(nil)
