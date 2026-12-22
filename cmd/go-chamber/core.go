package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/antigravity"
	"github.com/igorzygin/go-chamber/internal/adapters/claude"
	"github.com/igorzygin/go-chamber/internal/adapters/codex"
	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/git"
	"github.com/igorzygin/go-chamber/internal/adapters/hooks"
	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/lsp"
	"github.com/igorzygin/go-chamber/internal/adapters/mcpclient"
	"github.com/igorzygin/go-chamber/internal/adapters/native"
	"github.com/igorzygin/go-chamber/internal/adapters/nativetools"
	"github.com/igorzygin/go-chamber/internal/adapters/nettools"
	"github.com/igorzygin/go-chamber/internal/adapters/office"
	"github.com/igorzygin/go-chamber/internal/adapters/openai"
	"github.com/igorzygin/go-chamber/internal/adapters/opencode"
	"github.com/igorzygin/go-chamber/internal/adapters/router"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app"
	appext "github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/app/terminal"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type core struct {
	Version               string
	Home                  string
	DataDir               string
	OfficeDir             string
	SkillRoots            []string
	SessionFiles          fsys.SessionFiles
	Lock                  io.Closer
	Store                 *sqlite.Store
	EventLog              httpapi.MessageSearch
	Events                *hub.Hub
	CLIEnv                *app.CLIEnvSettings
	CodexFactory          *codex.Factory
	OpenCodeFactory       *opencode.Factory
	AntigravityFactory    *antigravity.Factory
	NativeFactory         *native.Factory
	NativeJobs            *nativecore.NativeJobs
	NativeMCP             *nativecore.NativeMCPSettings
	NativeMCPOAuth        *mcpclient.OAuthManager
	NativeLSP             *nativecore.NativeLSPSettings
	SkillService          *nativetools.SkillService
	NativePermissionRules *nativecore.NativePermissionRules
	NativeRuntimeSettings *nativecore.NativeRuntimeSettings
	NativeCompaction      *nativecore.NativeCompactionSettings
	NativeHooks           *nativecore.NativeHooksSettings
	NativeSessionSettings *nativecore.NativeSessionSettings
	NativeModelSettings   *nativecore.NativeModelSettings
	NativeCredentials     *nativecore.NativeCredentials
	NativeWebSettings     *nativecore.NativeWebSettings
	NativeUsage           *nativecore.NativeUsage
	ProjectKnowledge      *knowledge.ProjectKnowledge
	Extensions            *appext.Extensions
	Runtimes              *router.Router
	Manager               *app.Manager
	SessionExport         *sessionio.SessionExport
	SessionSearch         sessionio.SessionSearch
	SessionRefs           *sessionio.SessionReferences
	SessionMessages       *sessionio.SessionMessages
	Workspace             *sessionio.WorkspaceBrowser
	OfficeDocs            *sessionio.OfficeDocuments
	Trajectory            *sessionio.Trajectory
	Feedback              *knowledge.Feedback
	TeamBoards            *nativecore.TeamBoards
	AgentPages            *nativecore.AgentPages
	Worktrees             *app.Worktrees
	Terminals             *terminal.Terminals
}

func buildCore(ctx context.Context, opts runtimeOptions, makeTerminals func(dataDir, home string, sessions app.SessionRepo) *terminal.Terminals, errOut io.Writer) (*core, error) {
	if errOut == nil {
		errOut = os.Stderr
	}
	version, err := executableVersion()
	if err != nil {
		return nil, fmt.Errorf("identify build: %w", err)
	}
	dataDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	lock, err := lockDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	cleanup := func(c *core) {
		if c != nil {
			_ = c.Close()
		} else {
			_ = lock.Close()
		}
	}

	store, err := sqlite.Open(filepath.Join(dataDir, "go-chamber.db"))
	if err != nil {
		cleanup(nil)
		return nil, err
	}
	home, _ := os.UserHomeDir()
	var terminals *terminal.Terminals
	if makeTerminals != nil {
		terminals = makeTerminals(dataDir, home, store.Sessions())
	}
	eventLog := store.Events()
	events := hub.NewLogged(eventLog, func(err error) {
		_, _ = fmt.Fprintln(errOut, "event log:", err)
	})
	var claudeFactory *claude.Factory
	codexFactory := &codex.Factory{}
	openCodeFactory := &opencode.Factory{}
	antigravityFactory := &antigravity.Factory{}
	cliEnv := app.NewCLIEnvSettings(store.CLIEnv()).WithOnChange(func(agent domain.AgentKind) {
		switch agent {
		case domain.AgentClaude:
			if claudeFactory != nil {
				claudeFactory.InvalidateEnv()
			}
		case domain.AgentCodex:
			codexFactory.RecycleIdle()
		case domain.AgentOpenCode:
			openCodeFactory.RecycleIdle()
		case domain.AgentAntigravity:
			antigravityFactory.InvalidateEnv()
		}
	})
	if err := cliEnv.Warm(ctx); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	codexFactory.EnvSource = func() []string { return cliEnv.Env(domain.AgentCodex) }
	openCodeFactory.EnvSource = func() []string { return cliEnv.Env(domain.AgentOpenCode) }
	antigravityFactory.EnvSource = func() []string { return cliEnv.Env(domain.AgentAntigravity) }

	authPath := opts.NativeAuthPath
	if authPath == "" {
		authPath = filepath.Join(dataDir, "native", "codex.json")
	}
	nativeAuth := &openai.CodexAuth{Path: authPath}
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" && home != "" {
		codexHome = filepath.Join(home, ".codex")
	}
	codexGateway := &openai.CodexGatewayStore{Path: filepath.Join(dataDir, "native", "codex-gateway.json")}
	if codexHome != "" {
		codexGateway.ImportPath = filepath.Join(codexHome, "config.toml")
	}
	nativeRuntimeSettings := nativecore.NewNativeRuntimeSettings(store.NativeRuntimeSettings())
	maxAttemptsFn := func(ctx context.Context) int {
		n, err := nativeRuntimeSettings.RetryMaxAttempts(ctx)
		if err != nil || n < 1 {
			return 3
		}
		return n
	}
	nativeCodex := &openai.Client{
		Wire: openai.Codex, BaseURL: opts.NativeCodexURL, Credentials: nativeAuth,
		Gateway:             codexGateway,
		CodexCLIVersion:     codexFactory.ClientVersion,
		CodexReleaseVersion: (&codex.PublishedVersion{}).Version,
		MaxAttempts:         maxAttemptsFn,
	}
	routerCredentials := &openai.OpenRouterKeyStore{
		ManagedPath: filepath.Join(dataDir, "native", "openrouter.key"),
		Legacy:      openai.KeyFile{Path: opts.NativeRouterKey},
		EnvKey:      os.Getenv("OPENROUTER_API_KEY"),
	}
	openRouterClient := &openai.Client{
		Wire:        openai.OpenRouter,
		BaseURL:     opts.NativeRouterURL,
		Credentials: routerCredentials,
		MaxAttempts: maxAttemptsFn,
	}
	providers := map[string]native.Provider{
		"codex":      {Client: nativeCodex, Catalog: nativeCodex},
		"openrouter": {Client: openRouterClient, Catalog: openRouterClient},
	}
	var mcpServers []mcpclient.Config
	if opts.NativeMCP != "" {
		file, err := os.Open(opts.NativeMCP)
		if err != nil {
			_ = store.Close()
			_ = lock.Close()
			return nil, err
		}
		decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&mcpServers)
		_ = file.Close()
		if err != nil {
			_ = store.Close()
			_ = lock.Close()
			return nil, errors.New("invalid native MCP configuration")
		}
	}

	var manager *app.Manager
	reloadNative := func(id domain.SessionID) {
		if manager != nil {
			manager.ReloadNativeRuntime(id)
		}
	}
	nativeMCPSettings := nativecore.NewNativeMCPSettings(store.NativeMCP(), store.Sessions(), git.Repo{}.ProjectRoot, mcpServers).
		WithSessionOverrides(store.NativeSessionOverrides())
	nativeCompactionSettings := nativecore.NewNativeCompactionSettings(store.NativeCompaction(), store.Sessions(), git.Repo{}.ProjectRoot)
	nativeHooksSettings := nativecore.NewNativeHooksSettings(store.NativeHooks(), store.Sessions(), git.Repo{}.ProjectRoot).
		WithOnChange(reloadNative)
	nativePermissionRules := nativecore.NewNativePermissionRules(store.NativePermissionRules(), store.Sessions(), git.Repo{}.ProjectRoot, filepath.EvalSymlinks).
		WithProjectFile(fsys.ReadNativePermissionFile, git.Repo{}.Toplevel)
	nativeWebSettings := nativecore.NewNativeWebSettings(store.NativeWebSettings())
	nativeUsage := nativecore.NewNativeUsage(store.NativeUsage(), time.Now, func(err error) {
		_, _ = fmt.Fprintln(errOut, "native usage:", err)
	})
	projectKnowledge := knowledge.NewProjectKnowledge(store.ProjectKnowledge(), git.Repo{}.ProjectRoot, fsys.Reader{}, time.Now).
		WithSessions(store.Sessions()).WithMessageSources(store.HandoffSources())
	skillRoots := []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".codex", "skills")}
	officeDir, err := filepath.Abs(filepath.Join(dataDir, "office"))
	if err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	outputsDir, err := filepath.Abs(filepath.Join(dataDir, "outputs"))
	if err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	nativeJobs := nativecore.NewNativeJobs()
	sessionFiles := fsys.SessionFiles{Root: dataDir}
	toolRegistry := appext.NewToolRegistry()
	if err := toolRegistry.RegisterProvider(nativetools.Provider{NewTools: func(req app.StartRequest) *nativetools.Tools {
		return &nativetools.Tools{
			Cwd:                req.Cwd,
			StandaloneChat:     req.ChatWorkspace != "",
			ReadRoots:          append(append([]string{}, skillRoots...), filepath.Join(dataDir, "transcripts"), filepath.Join(officeDir, string(req.SessionID))),
			OutputDir:          filepath.Join(outputsDir, string(req.SessionID)),
			Jobs:               nativeJobs,
			SessionID:          req.SessionID,
			UsePersistentShell: nativeRuntimeSettings.PersistentShell,
		}
	}}); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	mcpOAuth := mcpclient.NewOAuthManager(store.NativeMCPOAuth())
	if err := toolRegistry.RegisterProvider(mcpclient.Provider{
		Load: func(ctx context.Context, req app.StartRequest) ([]mcpclient.Config, error) {
			return nativeMCPSettings.Effective(ctx, req.SessionID)
		},
		OAuth: mcpOAuth,
	}); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	nativeLSPSettings := nativecore.NewNativeLSPSettings(store.NativeLSP(), store.Sessions(), git.Repo{}.ProjectRoot)
	if err := toolRegistry.RegisterProvider(lsp.Provider{Settings: nativeLSPSettings}); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	skillService := &nativetools.SkillService{
		ExtraRoots: skillRoots,
		UserRoot:   filepath.Join(home, ".agents", "skills"),
		Prefs:      store.NativeSkillPrefs(),
		SessionOverrides: func(callCtx context.Context, id domain.SessionID) (map[string]bool, error) {
			ov, err := store.NativeSessionOverrides().LoadNativeSessionOverrides(callCtx, id)
			if err != nil {
				return nil, err
			}
			return ov.Skills, nil
		},
		OnChange: reloadNative,
	}
	if err := toolRegistry.RegisterProvider(nativetools.SkillsProvider{
		ExtraRoots: skillRoots,
		Prefs:      store.NativeSkillPrefs(),
		DisabledFor: func(callCtx context.Context, req app.StartRequest) (map[string]bool, error) {
			project := ""
			if req.ChatWorkspace == "" {
				dir := req.Cwd
				if req.WorktreeRepo != "" {
					dir = req.WorktreeRepo
				}
				if root, err := (git.Repo{}).ProjectRoot(callCtx, dir); err == nil && root != "" {
					project = root
				} else if dir != "" {
					project = filepath.Clean(dir)
				}
			}
			return skillService.EffectiveDisabled(callCtx, req.SessionID, project)
		},
	}); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	if err := toolRegistry.RegisterProvider(nettools.Provider{Load: nativeWebSettings.Get, Version: version}); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	nativeFactory := &native.Factory{
		ReadOnlyShellEnabled:      opts.NativeReadOnlyShell,
		GoalAuditor:               opts.NativeGoalAuditor,
		LoadImages:                native.LoadImages(filepath.Join(dataDir, "images")),
		LoadWorkspaceFile:         fsys.ReadWorkspaceText,
		OfficeDir:                 officeDir,
		CopyForkOfficeAttachments: sessionFiles.CopyAvailableOfficeAttachments,
		Repo:                      store.Conversations(),
		Providers:                 providers,
		SkillCommands:             func(cwd string) ([]app.Command, error) { return skillService.EnabledCommands(ctx, cwd) },
		Instructions:              func(cwd string) (string, error) { return skillService.InstructionsWithSkills(ctx, cwd) },
	}
	if err := nativeFactory.RegisterProviders(toolRegistry); err != nil {
		_ = store.Close()
		_ = lock.Close()
		return nil, err
	}
	commandRegistry := appext.NewCommandRegistry()
	hookRunner := appext.NewHookRunner()
	agentPresets := appext.NewAgentPresets(store.AgentPresets(), store.Sessions(), git.Repo{}.ProjectRoot, toolRegistry).
		WithPathResolver(filepath.EvalSymlinks).
		WithCommands(commandRegistry).WithHooks(hookRunner).WithHookFactory(hooks.New).
		WithLogger(func(format string, args ...any) { _, _ = fmt.Fprintf(errOut, format+"\n", args...) })
	extensions := &appext.Extensions{Tools: toolRegistry, Hooks: hookRunner, Commands: commandRegistry, Presets: agentPresets}
	nativeSessionSettings := nativecore.NewNativeSessionSettings(nativecore.NativeSessionSettingsConfig{
		Repo:        store.NativeSessionOverrides(),
		Sessions:    store.Sessions(),
		ProjectRoot: git.Repo{}.ProjectRoot,
		Runtime:     nativeRuntimeSettings,
		Compaction:  nativeCompactionSettings,
		Hooks:       nativeHooksSettings,
		MCP:         nativeMCPSettings,
		Skills:      skillService,
		Presets:     agentPresets,
		OnChange:    reloadNative,
	})
	nativeFactory.Extensions = extensions
	nativeFactory.SessionSettings = nativeSessionSettings
	nativeFactory.ProjectRoot = git.Repo{}.ProjectRoot
	nativeFactory.HookFactory = hooks.New
	nativeFactory.SessionInstructions = func(callCtx context.Context, sessionID domain.SessionID, cwd, project string, chatWorkspace domain.SessionID) (string, error) {
		if chatWorkspace != "" {
			return skillService.ChatInstructionsWithSkillsForSession(callCtx, sessionID, cwd)
		}
		return skillService.InstructionsWithSkillsForSession(callCtx, sessionID, cwd, project)
	}
	nativeFactory.SessionSkillCommands = func(callCtx context.Context, sessionID domain.SessionID, cwd, project string) ([]app.Command, error) {
		return skillService.EnabledCommandsForSession(callCtx, sessionID, cwd, project)
	}
	nativeFactory.ChatInstructions = func(cwd string) (string, error) {
		return skillService.ChatInstructionsWithSkills(ctx, cwd)
	}
	nativeFactory.PermissionRules = nativePermissionRules
	nativeFactory.Usage = nativeUsage
	nativeFactory.LoadTurnStepLimit = nativeRuntimeSettings.TurnStepLimit
	nativeFactory.LoadGoalMaxAutoTurns = nativeRuntimeSettings.GoalMaxAutoTurns
	nativeFactory.Jobs = nativeJobs
	nativeFactory.ProjectKnowledge = projectKnowledge
	accounts := &openai.NativeAccounts{Auth: nativeAuth, OpenRouter: routerCredentials, Context: ctx, OnLogin: nativeFactory.InvalidateModels}
	nativeFactory.Accounts = accounts
	nativeModelSettings := nativecore.NewNativeModelSettings(store.NativeModelSettings(), nativeFactory, func(ctx context.Context, dir string) string {
		p, _ := (git.Repo{}).ProjectRoot(ctx, dir)
		return p
	})
	nativeCredentials := nativecore.NewNativeCredentials(routerCredentials, nativeAuth, nativeFactory.InvalidateModels).
		WithOnCodexLogout(accounts.CancelLogin).WithCodexGateway(codexGateway)

	runtimes := &router.Router{
		Native:   nativeFactory,
		Codex:    codexFactory,
		Accounts: codexFactory,
		Quotas:   codexFactory,
	}
	if !opts.NoClaude {
		claudeFactory = &claude.Factory{
			EnvSource: func() []string { return cliEnv.Env(domain.AgentClaude) },
		}
		runtimes.Claude = claudeFactory
	}
	if !opts.NoOpenCode {
		runtimes.OpenCode = openCodeFactory
	}
	if !opts.NoAntigravity {
		runtimes.Antigravity = antigravityFactory
	}

	titler := &claude.Titler{
		EnvSource: func() []string { return cliEnv.Env(domain.AgentClaude) },
	}
	manager = app.NewManager(app.ManagerConfig{
		Presets:               agentPresets,
		CopyNativeOverrides:   nativeSessionSettings.Copy,
		DeleteNativeOverrides: nativeSessionSettings.Delete,
		NativeGoals:           store.NativeGoals(),
		NativeJobs:            nativeJobs,
		Repo:                  store.Sessions(),
		Transcripts:           fsys.TranscriptFiles{Root: dataDir},
		ChatFolders:           fsys.ChatFolders{Root: filepath.Join(dataDir, "chats")},
		ChatDefaults:          store.ChatDefaults(),
		Runtimes:              runtimes,
		Accounts:              runtimes,
		Quotas:                store.Quotas(),
		QuotaProvider:         runtimes,
		Bus:                   events,
		History:               events,
		Models:                runtimes,
		IdleTimeout:           opts.IdleTimeout,
		CodexIdleTimeout:      opts.CodexIdleTimeout,
		Logf:                  func(format string, args ...any) { _, _ = fmt.Fprintf(errOut, format+"\n", args...) },
		Titlers:               map[domain.AgentKind]app.Titler{domain.AgentClaude: titler, domain.AgentCodex: titler},
		Eraser:                app.Erasers{sessionFiles, store},
		Folders:               fsys.Reader{},
		CLIs:                  fsys.PathCLIs{},
		Terminals:             terminals,
	})
	worktrees := app.NewWorktrees(app.WorktreesConfig{
		Sessions:  manager,
		Git:       git.Repo{},
		Root:      filepath.Join(dataDir, "worktrees"),
		Folders:   fsys.Reader{},
		Terminals: terminals,
	})
	teamBoards := nativecore.NewTeamBoards(store.TeamBoards(), store.Sessions(), events, time.Now)
	agentPages := nativecore.NewAgentPages(store.AgentPages(), store.Sessions(), manager)
	nativeFactory.TeamBoards = teamBoards
	nativeFactory.AgentPages = agentPages
	nativeFactory.ChildAgents = manager.ChildAgents(worktrees)
	nativeFactory.StartChild = func(ctx context.Context, parent domain.SessionID, req app.NativeChildRequest) (domain.SessionSnapshot, error) {
		return manager.StartNativeChild(ctx, parent, req, worktrees)
	}
	sessionSearch := store.SessionSearch()
	sessionRefs := sessionio.NewSessionReferences(store.Sessions(), store.LogPages(), events)
	manager.WithSessionReferences(sessionRefs)
	manager.WithNativeModelSettings(nativeModelSettings)
	sessionExport := sessionio.NewSessionExport(store.Sessions(), store.LogPages(), events, sessionFiles, time.Now).
		WithFeedback(store.Feedback()).
		WithAgentPages(store.AgentPages())
	sessionMessages := sessionio.NewSessionMessages(manager, nil, time.Now)
	nativeFactory.SessionSearch = sessionSearch
	nativeFactory.SessionReader = store.Sessions()
	nativeFactory.SessionPages = store.LogPages()
	nativeFactory.SessionLastSeq = events
	nativeFactory.SessionMessages = sessionMessages
	workspaceBrowser := sessionio.NewWorkspaceBrowser(store.Sessions(), fsys.WorkspaceBrowserFS{})
	officeDocs := sessionio.NewOfficeDocuments(office.NewSofficeEngine(""), fsys.OfficeStore{DataDir: dataDir}).
		WithTextExtractor(office.TextExtractor{})
	nativeFactory.OfficeDocuments = officeDocs
	trajectory := sessionio.NewTrajectory(store.Sessions(), store.TrajectoryReader(), events)
	feedback := knowledge.NewFeedback(store.Sessions(), store.Feedback(), store, time.Now)

	c := &core{
		Version:               version,
		Home:                  home,
		DataDir:               dataDir,
		OfficeDir:             officeDir,
		SkillRoots:            skillRoots,
		SessionFiles:          sessionFiles,
		Lock:                  lock,
		Store:                 store,
		EventLog:              eventLog,
		Events:                events,
		CLIEnv:                cliEnv,
		CodexFactory:          codexFactory,
		OpenCodeFactory:       openCodeFactory,
		AntigravityFactory:    antigravityFactory,
		NativeFactory:         nativeFactory,
		NativeJobs:            nativeJobs,
		NativeMCP:             nativeMCPSettings,
		NativeMCPOAuth:        mcpOAuth,
		NativeLSP:             nativeLSPSettings,
		SkillService:          skillService,
		NativePermissionRules: nativePermissionRules,
		NativeRuntimeSettings: nativeRuntimeSettings,
		NativeCompaction:      nativeCompactionSettings,
		NativeHooks:           nativeHooksSettings,
		NativeSessionSettings: nativeSessionSettings,
		NativeModelSettings:   nativeModelSettings,
		NativeCredentials:     nativeCredentials,
		NativeWebSettings:     nativeWebSettings,
		NativeUsage:           nativeUsage,
		ProjectKnowledge:      projectKnowledge,
		Extensions:            extensions,
		Runtimes:              runtimes,
		Manager:               manager,
		SessionExport:         sessionExport,
		SessionSearch:         sessionSearch,
		SessionRefs:           sessionRefs,
		SessionMessages:       sessionMessages,
		Workspace:             workspaceBrowser,
		OfficeDocs:            officeDocs,
		Trajectory:            trajectory,
		Feedback:              feedback,
		TeamBoards:            teamBoards,
		AgentPages:            agentPages,
		Worktrees:             worktrees,
		Terminals:             terminals,
	}
	if _, err := manager.Restore(ctx); err != nil {
		cleanup(c)
		return nil, err
	}
	return c, nil
}

func (c *core) Close() error {
	if c == nil {
		return nil
	}
	if c.NativeJobs != nil {
		c.NativeJobs.CloseAll()
	}
	if c.Manager != nil {
		c.Manager.Close()
	}
	if c.Terminals != nil {
		c.Terminals.CloseAll()
	}
	if c.NativeFactory != nil {
		_ = c.NativeFactory.Close()
	}
	if c.OpenCodeFactory != nil {
		_ = c.OpenCodeFactory.Close()
	}
	if c.Store != nil {
		c.Store.Close()
	}
	if c.Lock != nil {
		_ = c.Lock.Close()
	}
	return nil
}
