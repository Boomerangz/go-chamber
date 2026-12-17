// Command go-chamber serves the web UI for Claude Code and Codex sessions.
// It is the composition root: the only place where adapters meet the app.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/claude"
	"github.com/igorzygin/go-chamber/internal/adapters/codex"
	"github.com/igorzygin/go-chamber/internal/adapters/command"
	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/git"
	"github.com/igorzygin/go-chamber/internal/adapters/githost"
	"github.com/igorzygin/go-chamber/internal/adapters/hooks"
	"github.com/igorzygin/go-chamber/internal/adapters/hostmonitor"
	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	mcpapi "github.com/igorzygin/go-chamber/internal/adapters/mcp"
	"github.com/igorzygin/go-chamber/internal/adapters/mcpclient"
	"github.com/igorzygin/go-chamber/internal/adapters/native"
	"github.com/igorzygin/go-chamber/internal/adapters/nativetools"
	"github.com/igorzygin/go-chamber/internal/adapters/nettools"
	"github.com/igorzygin/go-chamber/internal/adapters/oauth"
	"github.com/igorzygin/go-chamber/internal/adapters/openai"
	"github.com/igorzygin/go-chamber/internal/adapters/opencode"
	"github.com/igorzygin/go-chamber/internal/adapters/pty"
	"github.com/igorzygin/go-chamber/internal/adapters/router"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/adapters/terminalscreen"
	"github.com/igorzygin/go-chamber/internal/adapters/webpush"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/igorzygin/go-chamber/web"
)

// Hash once at startup: rebuilding the file under a running server must not
// advertise a version it isn't serving yet.
func executableVersion() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go-chamber:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("go-chamber", flag.ContinueOnError)
	addr := fl.String("addr", "127.0.0.1:7777", "listen address")
	terminalV2 := fl.Bool("terminal-v2", false, "enable experimental resumable terminal protocol v2")
	useTmux := fl.Bool("tmux", true, "keep terminal shells in tmux so they survive a restart (when tmux is installed)")
	home, _ := os.UserHomeDir()
	dataDir := fl.String("data", filepath.Join(home, ".go-chamber"), "data directory")
	nativeMCP := fl.String("native-mcp", "", "JSON file with explicitly configured native MCP servers")
	nativeAuthPath := fl.String("native-codex-auth", "", "native Codex OAuth file; defaults to data/native/codex.json")
	nativeCodexURL := fl.String("native-codex-url", "", "native Codex endpoint override")
	nativeRouterURL := fl.String("native-openrouter-url", "", "OpenRouter compatible endpoint override")
	nativeReadOnlyShell := fl.Bool("native-read-only-shell", false, "enable the experimental macOS sandbox for Native read-only shell commands")
	nativeGoalAuditor := fl.String("native-goal-auditor", "", "provider:model that audits /goal progress; defaults to the session's model")
	nativeRouterKey := fl.String("native-openrouter-key-file", "", "OpenRouter key file (otherwise OPENROUTER_API_KEY)")
	codexIdle := fl.Duration("codex-idle-timeout", 2*time.Minute, "unload idle Codex threads after this long (0 keeps them)")
	idle := fl.Duration("idle-timeout", 15*time.Minute, "close idle Claude processes after this long (0 keeps them)")
	mergeWatchInterval := fl.Duration("git-merge-watch-interval", 30*time.Second, "polling interval for active GitHub merge watches")
	mcpApprovals := fl.Bool("mcp-allow-approvals", false, "let MCP clients grant agents' permission requests (they can always deny)")
	mcpCommands := fl.Bool("mcp-allow-commands", false, "let authenticated MCP clients run bounded commands as the go-chamber server user (unsafe; off by default)")
	mcpAutoReview := fl.Bool("mcp-allow-auto-review", false, "let MCP clients delegate Codex approval requests to its reviewer agent (off by default)")
	noClaude := fl.Bool("no-claude", false, "disable the Claude agent: its processes are never started")
	noOpenCode := fl.Bool("no-opencode", false, "disable the OpenCode agent: its server is never started")
	publicURL := fl.String("public-url", "", "public origin OAuth clients reach (https://host); empty follows each request")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *mergeWatchInterval <= 0 {
		return errors.New("-git-merge-watch-interval must be positive")
	}
	version, err := executableVersion()
	if err != nil {
		return fmt.Errorf("identify build: %w", err)
	}
	// Worktrees are created from inside other repositories, so the data
	// directory must not be relative.
	data, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	dataDir = &data
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	lock, err := lockDataDir(*dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	tokenPath := filepath.Join(*dataDir, "token")
	token, freshToken, err := tokenFile(tokenPath)
	if err != nil {
		return err
	}
	store, err := sqlite.Open(filepath.Join(*dataDir, "go-chamber.db"))
	if err != nil {
		return err
	}
	defer store.Close()

	eventLog := store.Events()
	events := hub.NewLogged(eventLog, func(err error) {
		_, _ = fmt.Fprintln(os.Stderr, "event log:", err)
	})
	codexFactory := &codex.Factory{}
	openCodeFactory := &opencode.Factory{}
	defer func() { _ = openCodeFactory.Close() }()
	authPath := *nativeAuthPath
	if authPath == "" {
		authPath = filepath.Join(*dataDir, "native", "codex.json")
	}
	nativeAuth := &openai.CodexAuth{Path: authPath}
	nativeCodex := &openai.Client{
		Wire: openai.Codex, BaseURL: *nativeCodexURL, Credentials: nativeAuth,
		CodexCLIVersion:     codexFactory.ClientVersion,
		CodexReleaseVersion: (&codex.PublishedVersion{}).Version,
	}
	var routerCredentials openai.CredentialSource
	if *nativeRouterKey != "" {
		routerCredentials = openai.KeyFile{Path: *nativeRouterKey}
	} else if key := os.Getenv("OPENROUTER_API_KEY"); key != "" {
		routerCredentials = openai.StaticCredentials{Token: key}
	}
	providers := map[string]native.Provider{"codex": {Client: nativeCodex, Catalog: nativeCodex}}
	if routerCredentials != nil {
		client := &openai.Client{Wire: openai.OpenRouter, BaseURL: *nativeRouterURL, Credentials: routerCredentials}
		providers["openrouter"] = native.Provider{Client: client, Catalog: client}
	}
	var mcpServers []mcpclient.Config
	if *nativeMCP != "" {
		file, err := os.Open(*nativeMCP)
		if err != nil {
			return err
		}
		decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&mcpServers)
		_ = file.Close()
		if err != nil {
			return errors.New("invalid native MCP configuration")
		}
	}
	nativeMCPSettings := app.NewNativeMCPSettings(store.NativeMCP(), store.Sessions(), git.Repo{}.ProjectRoot, mcpServers)
	nativePermissionRules := app.NewNativePermissionRules(store.NativePermissionRules(), store.Sessions(), git.Repo{}.ProjectRoot, filepath.EvalSymlinks).
		WithProjectFile(fsys.ReadNativePermissionFile, git.Repo{}.Toplevel)
	nativeRuntimeSettings := app.NewNativeRuntimeSettings(store.NativeRuntimeSettings())
	nativeUsage := app.NewNativeUsage(store.NativeUsage(), time.Now, func(err error) {
		_, _ = fmt.Fprintln(os.Stderr, "native usage:", err)
	})
	projectKnowledge := app.NewProjectKnowledge(store.ProjectKnowledge(), git.Repo{}.ProjectRoot, fsys.Reader{}, time.Now).
		WithSessions(store.Sessions()).WithMessageSources(store.HandoffSources())
	skillRoots := []string{filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".codex", "skills")}
	nativeWebSettings := app.NewNativeWebSettings(store.NativeWebSettings())
	officeDir, err := filepath.Abs(filepath.Join(*dataDir, "office"))
	if err != nil {
		return err
	}
	outputsDir, err := filepath.Abs(filepath.Join(*dataDir, "outputs"))
	if err != nil {
		return err
	}
	nativeJobs := app.NewNativeJobs()
	defer nativeJobs.CloseAll()
	sessionFiles := fsys.SessionFiles{Root: *dataDir}
	toolRegistry := app.NewToolRegistry()
	if err := toolRegistry.RegisterProvider(nativetools.Provider{NewTools: func(req app.StartRequest) *nativetools.Tools {
		return &nativetools.Tools{Cwd: req.Cwd, StandaloneChat: req.ChatWorkspace != "", ReadRoots: append(append([]string{}, skillRoots...), filepath.Join(*dataDir, "transcripts"), filepath.Join(officeDir, string(req.SessionID))), OutputDir: filepath.Join(outputsDir, string(req.SessionID)), Jobs: nativeJobs, SessionID: req.SessionID, UsePersistentShell: nativeRuntimeSettings.PersistentShell}
	}}); err != nil {
		return err
	}
	if err := toolRegistry.RegisterProvider(mcpclient.Provider{Load: func(ctx context.Context, req app.StartRequest) ([]mcpclient.Config, error) {
		return nativeMCPSettings.Effective(ctx, req.SessionID)
	}}); err != nil {
		return err
	}
	if err := toolRegistry.RegisterProvider(nativetools.SkillsProvider{ExtraRoots: skillRoots}); err != nil {
		return err
	}
	if err := toolRegistry.RegisterProvider(nettools.Provider{Load: nativeWebSettings.Get, Version: version}); err != nil {
		return err
	}
	nativeFactory := &native.Factory{ReadOnlyShellEnabled: *nativeReadOnlyShell, GoalAuditor: *nativeGoalAuditor, LoadImages: native.LoadImages(filepath.Join(*dataDir, "images")), LoadWorkspaceFile: fsys.ReadWorkspaceText, OfficeDir: officeDir, CopyForkOfficeAttachments: sessionFiles.CopyAvailableOfficeAttachments, Repo: store.Conversations(), Providers: providers, SkillCommands: func(cwd string) ([]app.Command, error) { return nativetools.SkillCommands(cwd, skillRoots) }, Instructions: func(cwd string) (string, error) { return nativetools.InstructionsWithSkills(cwd, skillRoots) }}
	if err := nativeFactory.RegisterProviders(toolRegistry); err != nil {
		return err
	}
	commandRegistry := app.NewCommandRegistry()
	hookRunner := app.NewHookRunner()
	agentPresets := app.NewAgentPresets(store.AgentPresets(), store.Sessions(), git.Repo{}.ProjectRoot, toolRegistry).
		WithPathResolver(filepath.EvalSymlinks).
		WithCommands(commandRegistry).WithHooks(hookRunner).WithHookFactory(hooks.New).
		WithLogger(func(format string, args ...any) { _, _ = fmt.Fprintf(os.Stderr, format+"\n", args...) })
	extensions := &app.Extensions{Tools: toolRegistry, Hooks: hookRunner, Commands: commandRegistry, Presets: agentPresets}
	nativeFactory.Extensions = extensions
	nativeFactory.ChatInstructions = func(cwd string) (string, error) {
		return nativetools.ChatInstructionsWithSkills(cwd, skillRoots)
	}
	nativeFactory.PermissionRules = nativePermissionRules
	nativeFactory.Usage = nativeUsage
	nativeFactory.LoadTurnStepLimit = nativeRuntimeSettings.TurnStepLimit
	nativeFactory.Jobs = nativeJobs
	nativeFactory.ProjectKnowledge = projectKnowledge
	nativeFactory.Accounts = &openai.NativeAccounts{Auth: nativeAuth, OpenRouter: routerCredentials, Context: ctx, OnLogin: nativeFactory.InvalidateModels}
	defer func() { _ = nativeFactory.Close() }()
	runtimes := &router.Router{
		Native:   nativeFactory,
		Codex:    codexFactory,
		Accounts: codexFactory,
		Quotas:   codexFactory,
	}
	if !*noClaude {
		runtimes.Claude = &claude.Factory{}
	}
	if !*noOpenCode {
		runtimes.OpenCode = openCodeFactory
	}
	var screens app.TerminalScreenFactory
	if *terminalV2 {
		screens = terminalscreen.Factory{}
	}
	terminals := app.NewTerminals(app.TerminalsConfig{
		Screens:  screens,
		PTYs:     shellFactory(*useTmux, *dataDir),
		Sessions: store.Sessions(),
		Home:     home,
		Folders:  fsys.Reader{},
		Shell:    os.Getenv("SHELL"),
	})
	// Closing shells also ends their WebSockets, which Shutdown doesn't track.
	defer terminals.CloseAll()
	if err := terminals.Restore(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "restore terminals:", err)
	}
	// Neither headless Claude nor Codex's app-server names its sessions.
	titler := &claude.Titler{}
	manager := app.NewManager(app.ManagerConfig{
		Presets:          agentPresets,
		NativeGoals:      store.NativeGoals(),
		NativeJobs:       nativeJobs,
		Repo:             store.Sessions(),
		Transcripts:      fsys.TranscriptFiles{Root: *dataDir},
		ChatFolders:      fsys.ChatFolders{Root: filepath.Join(*dataDir, "chats")},
		ChatDefaults:     store.ChatDefaults(),
		Runtimes:         runtimes,
		Accounts:         runtimes,
		Quotas:           store.Quotas(),
		QuotaProvider:    runtimes,
		Bus:              events,
		History:          events,
		Models:           runtimes,
		IdleTimeout:      *idle,
		CodexIdleTimeout: *codexIdle,
		Logf:             func(format string, args ...any) { _, _ = fmt.Fprintf(os.Stderr, format+"\n", args...) },
		Titlers:          map[domain.AgentKind]app.Titler{domain.AgentClaude: titler, domain.AgentCodex: titler},
		Eraser:           app.Erasers{sessionFiles, store},
		Folders:          fsys.Reader{},
		CLIs:             fsys.PathCLIs{},
		Terminals:        terminals,
	})
	defer manager.Close()
	worktrees := app.NewWorktrees(app.WorktreesConfig{
		Sessions:  manager,
		Git:       git.Repo{},
		Root:      filepath.Join(*dataDir, "worktrees"),
		Folders:   fsys.Reader{},
		Terminals: terminals,
	})
	nativeFactory.StartChild = func(ctx context.Context, parent domain.SessionID, req app.NativeChildRequest) (domain.SessionSnapshot, error) {
		return manager.StartNativeChild(ctx, parent, req, worktrees)
	}
	if _, err := manager.Restore(ctx); err != nil {
		return err
	}

	push, err := webpush.Open(*dataDir, "mailto:go-chamber@localhost")
	if err != nil {
		return err
	}
	notifySub := events.Subscribe()
	defer notifySub.Close()
	// Where the owner is, told by their open pages: no push for what they watch.
	presence := app.NewPresence()
	go app.NewNotifications(store.Sessions()).SkipWatched(presence).Watch(ctx, notifySub.Events(), push)

	mcp := mcpapi.New(mcpapi.Config{
		Sessions:          manager,
		Worktrees:         worktrees,
		Commands:          command.Runner{},
		AllowCommands:     *mcpCommands,
		AllowAutoReviewer: *mcpAutoReview,
		Events:            events,
		AllowApprovals:    *mcpApprovals,
	})
	mcp.Watch(ctx)
	auth := oauth.New(oauth.Config{Tokens: store.OAuthTokens(), Base: *publicURL})
	if err := store.InterruptNativeAutoReviews(ctx); err != nil {
		return err
	}
	if err := store.InterruptPullRequestPublications(ctx); err != nil {
		return err
	}
	queueSub := events.Subscribe()
	defer queueSub.Close()
	messageQueue := app.NewMessageQueue(ctx, manager, store.MessageQueue())
	if err := messageQueue.Restore(); err != nil {
		return err
	}
	go messageQueue.Watch(queueSub.Events())
	launchScheduled := func(ctx context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		return manager.LaunchScheduledTask(ctx, task, worktrees)
	}
	scheduledTasks := app.NewScheduledTasks(store.ScheduledTasks(), launchScheduled, events, time.Now).
		WithLoopFiles(fsys.ScheduledLoops{Home: home, Toplevel: (git.Repo{}).Toplevel}).
		WithMessageQueue(messageQueue).WithWorktreeCleanup(worktrees)
	nativeFactory.Schedules = scheduledTasks
	if err := scheduledTasks.Restore(ctx); err != nil {
		return err
	}
	scheduleCtx, stopSchedule := context.WithCancel(ctx)
	scheduleDone := make(chan struct{})
	go func() {
		defer close(scheduleDone)
		scheduledTasks.Watch(scheduleCtx, 5*time.Second, func(err error) {
			_, _ = fmt.Fprintln(os.Stderr, "scheduled tasks:", err)
		})
	}()
	defer func() { stopSchedule(); <-scheduleDone }()
	gitHost := githost.CLI{}
	pullRequests := app.NewPullRequests(manager, git.Repo{}, gitHost)
	pullRequestActivity := app.NewPullRequestActivity(pullRequests, gitHost)
	mergeWatcher := app.NewGitBoardMergeWatcher(store.GitBoardMergeWatches(), gitHost, push)
	mergeWatchCtx, stopMergeWatcher := context.WithCancel(ctx)
	mergeWatchDone := make(chan struct{})
	go func() {
		defer close(mergeWatchDone)
		mergeWatcher.Watch(mergeWatchCtx, *mergeWatchInterval, func(err error) {
			_, _ = fmt.Fprintln(os.Stderr, "git merge notification:", err)
		})
	}()
	defer func() {
		stopMergeWatcher()
		<-mergeWatchDone
	}()
	gitBoard := app.NewGitBoard(git.Repo{}, gitHost).WithCheckout(worktrees, git.Repo{}, manager).
		WithDiscussions(gitHost, store.GitBoardPublications(), pullRequestActivity).WithMergeWatcher(mergeWatcher)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: httpapi.Bounded(httpapi.NewServer(httpapi.Config{
			Version:                 version,
			Lifecycle:               ctx,
			Monitor:                 hostmonitor.New(),
			RTCSettings:             store.RTCSettings(),
			Token:                   token,
			Static:                  web.Dist(),
			Sessions:                manager,
			Events:                  events,
			Terminals:               terminals,
			Folders:                 app.NewFolders(app.FoldersConfig{Reader: fsys.Reader{}, Home: home}),
			Search:                  eventLog,
			ImagesDir:               filepath.Join(*dataDir, "images"),
			OfficeDir:               officeDir,
			ReadWorkspaceAttachment: fsys.ReadWorkspaceFile,
			Complete: app.NewCompleter(app.CompleterConfig{
				Sessions:   store.Sessions(),
				Files:      &fsys.Files{},
				Commands:   runtimes,
				Extensions: extensions,
			}),
			Worktrees:             worktrees,
			NativeMCP:             nativeMCPSettings,
			NativePermissionRules: nativePermissionRules,
			Extensions:            extensions,
			NativeUsage:           nativeUsage,
			NativeRuntimeSettings: nativeRuntimeSettings,
			NativeWebSettings:     nativeWebSettings,
			NativeSkills: httpapi.SkillCatalogFunc(func(_ context.Context, cwd string) ([]app.Skill, error) {
				return nativetools.DiscoverSkills(cwd, skillRoots)
			}),
			ProjectKnowledge:      projectKnowledge,
			ProjectKnowledgeRuns:  app.NewProjectKnowledgeRuns(projectKnowledge, manager, worktrees, messageQueue),
			MultiRuns: app.NewMultiRuns(ctx, store.MultiRuns(), manager, worktrees, git.Repo{}, events, fsys.SessionFiles{Root: *dataDir}).
				WithOfficeAttachments(sessionFiles),
			NativeHandoffs: app.NewNativeHandoffs(manager, worktrees, git.Repo{}, store.HandoffSources()).
				WithOfficeAttachments(officeDir, sessionFiles.CopyAvailableOfficeAttachments),
			NativeReviews:           app.NewNativeReviews(ctx, manager, worktrees, nativeFactory, store.NativeReviews()).WithPullRequests(pullRequests),
			PullRequests:            pullRequests,
			PullRequestPublications: app.NewPullRequestPublications(pullRequests, store.NativeReviews(), gitHost, store.PullRequestPublications()),
			PullRequestActivity:     pullRequestActivity,
			GitBoard:                gitBoard,
			GitContextSources:       store.GitContextSources(),
			MessageQueue:            messageQueue,
			ScheduledTasks:          scheduledTasks,
			Walkthroughs:            app.NewWalkthroughs(ctx, worktrees, nativeFactory.ModelClient(), nativeFactory, store.Walkthroughs()).WithPullRequests(pullRequests),
			Push:                    push,
			Presence:                presence,
			RequestLog:              os.Stderr,
			Files:                   app.NewSessionFiles(store.Sessions(), fsys.Resolver{}),
			History: app.NewHistory(app.HistoryConfig{
				Repo: store.Sessions(),
				Bus:  events,
				Sources: map[domain.AgentKind]app.TranscriptSource{
					domain.AgentClaude: claude.NewHistory(claudeProjects(home)),
					domain.AgentCodex:  codexFactory,
				},
			}),
			MCP:   mcp.Handler(),
			OAuth: auth,
		})),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if exposedWithoutTLS(*addr) {
		_, _ = fmt.Fprintf(os.Stderr, "go-chamber: warning: %s is reachable beyond this machine over plain HTTP; the token and cookie cross the network in clear (put a TLS proxy in front, or listen on 127.0.0.1)\n", *addr)
	}
	announce(out, ln.Addr().String(), token, tokenPath, freshToken, isTerminal(out))

	// MCP clients hold streams and calls open, which Shutdown would wait on;
	// closed once the listener is, so no new ones arrive.
	srv.RegisterOnShutdown(mcp.Close)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		terminals.CloseAll()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// loadOrCreateToken keeps the access token stable across restarts so that
// bookmarked URLs and installed PWAs keep working.
func loadOrCreateToken(path string) (string, error) {
	t, _, err := tokenFile(path)
	return t, err
}

// claudeProjects is where the Claude CLI keeps transcripts; CLAUDE_CONFIG_DIR
// moves its whole config directory.
func claudeProjects(home string) string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "projects")
	}
	return filepath.Join(home, ".claude", "projects")
}

// The rename routes are found by type assertion; keep them reachable.
var (
	_ httpapi.SessionRenamer  = (*app.Manager)(nil)
	_ httpapi.SessionWatcher  = (*app.Manager)(nil)
	_ httpapi.PresenceTracker = (*app.Presence)(nil)
	_ httpapi.TerminalRenamer = (*app.Terminals)(nil)
)

// shellFactory keeps shells in tmux, so they outlive a restart, when tmux is
// installed. launchd's PATH lacks the Homebrew directories. The tmux socket
// is named after the data directory: instances with other data never see
// each other's shells.
func shellFactory(useTmux bool, dataDir string) app.PTYFactory {
	if !useTmux {
		return pty.Factory{}
	}
	for _, bin := range []string{"tmux", "/opt/homebrew/bin/tmux", "/usr/local/bin/tmux"} {
		if path, err := exec.LookPath(bin); err == nil {
			abs, _ := filepath.Abs(dataDir)
			sum := sha256.Sum256([]byte(abs))
			_, _ = fmt.Fprintln(os.Stderr, "terminals: persistent via", path)
			return pty.Tmux{Bin: path, Socket: "go-chamber-" + hex.EncodeToString(sum[:4])}
		}
	}
	_, _ = fmt.Fprintln(os.Stderr, "terminals: tmux not found, shells end with the server")
	return pty.Factory{}
}
