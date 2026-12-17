package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/claude"
	"github.com/igorzygin/go-chamber/internal/adapters/command"
	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/git"
	"github.com/igorzygin/go-chamber/internal/adapters/githost"
	"github.com/igorzygin/go-chamber/internal/adapters/hostmonitor"
	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	mcpapi "github.com/igorzygin/go-chamber/internal/adapters/mcp"
	"github.com/igorzygin/go-chamber/internal/adapters/nativetools"
	"github.com/igorzygin/go-chamber/internal/adapters/oauth"
	"github.com/igorzygin/go-chamber/internal/adapters/sdk"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/adapters/terminalscreen"
	"github.com/igorzygin/go-chamber/internal/adapters/webpush"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/igorzygin/go-chamber/web"
)

func serve(ctx context.Context, args []string, out io.Writer) error {
	fl := flag.NewFlagSet("go-chamber", flag.ContinueOnError)
	opts := defaultRuntimeOptions()
	registerRuntimeFlags(fl, &opts)
	addr := fl.String("addr", "127.0.0.1:7777", "listen address")
	terminalV2 := fl.Bool("terminal-v2", false, "enable experimental resumable terminal protocol v2")
	useTmux := fl.Bool("tmux", true, "keep terminal shells in tmux so they survive a restart (when tmux is installed)")
	mergeWatchInterval := fl.Duration("git-merge-watch-interval", 30*time.Second, "polling interval for active GitHub merge watches")
	mcpApprovals := fl.Bool("mcp-allow-approvals", false, "let MCP clients grant agents' permission requests (they can always deny)")
	mcpCommands := fl.Bool("mcp-allow-commands", false, "let authenticated MCP clients run bounded commands as the go-chamber server user (unsafe; off by default)")
	mcpAutoReview := fl.Bool("mcp-allow-auto-review", false, "let MCP clients delegate Codex approval requests to its reviewer agent (off by default)")
	publicURL := fl.String("public-url", "", "public origin OAuth clients reach (https://host); empty follows each request")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *mergeWatchInterval <= 0 {
		return errors.New("-git-merge-watch-interval must be positive")
	}

	absData, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absData, 0o700); err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	var screens app.TerminalScreenFactory
	if *terminalV2 {
		screens = terminalscreen.Factory{}
	}
	// Terminals need Store, which is opened by buildCore; open a lightweight
	// Store handle or attach terminals after buildCore? buildCore opens Store
	// and takes terminals; we can construct terminals after buildCore if we
	// pass nil and set it, or open store in buildCore. Actually, terminals only
	// needs store.Sessions(), so let's build core first and wire terminals!
	c, err := buildCore(ctx, opts, nil, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	tokenPath := filepath.Join(c.DataDir, "token")
	token, freshToken, err := tokenFile(tokenPath)
	if err != nil {
		return err
	}

	terminals := app.NewTerminals(app.TerminalsConfig{
		Screens:  screens,
		PTYs:     shellFactory(*useTmux, c.DataDir),
		Sessions: c.Store.Sessions(),
		Home:     home,
		Folders:  fsys.Reader{},
		Shell:    os.Getenv("SHELL"),
	})
	c.Terminals = terminals
	if err := terminals.Restore(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "restore terminals:", err)
	}

	push, err := webpush.Open(c.DataDir, "mailto:go-chamber@localhost")
	if err != nil {
		return err
	}
	notifySub := c.Events.Subscribe()
	defer notifySub.Close()
	presence := app.NewPresence()
	go app.NewNotifications(c.Store.Sessions()).SkipWatched(presence).Watch(ctx, notifySub.Events(), push)

	mcp := mcpapi.New(mcpapi.Config{
		Sessions:          c.Manager,
		Worktrees:         c.Worktrees,
		Commands:          command.Runner{},
		AllowCommands:     *mcpCommands,
		AllowAutoReviewer: *mcpAutoReview,
		Events:            c.Events,
		AllowApprovals:    *mcpApprovals,
		Search:            c.SessionSearch,
	})
	mcp.Watch(ctx)
	auth := oauth.New(oauth.Config{Tokens: c.Store.OAuthTokens(), Base: *publicURL})
	if err := c.Store.InterruptNativeAutoReviews(ctx); err != nil {
		return err
	}
	if err := c.Store.InterruptPullRequestPublications(ctx); err != nil {
		return err
	}
	queueSub := c.Events.Subscribe()
	defer queueSub.Close()
	messageQueue := app.NewMessageQueue(ctx, c.Manager, c.Store.MessageQueue())
	if err := messageQueue.Restore(); err != nil {
		return err
	}
	go messageQueue.Watch(queueSub.Events())
	launchScheduled := func(ctx context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		return c.Manager.LaunchScheduledTask(ctx, task, c.Worktrees)
	}
	scheduledTasks := app.NewScheduledTasks(c.Store.ScheduledTasks(), launchScheduled, c.Events, time.Now).
		WithLoopFiles(fsys.ScheduledLoops{Home: c.Home, Toplevel: (git.Repo{}).Toplevel}).
		WithMessageQueue(messageQueue).WithWorktreeCleanup(c.Worktrees)
	c.NativeFactory.Schedules = scheduledTasks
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
	pullRequests := app.NewPullRequests(c.Manager, git.Repo{}, gitHost)
	pullRequestActivity := app.NewPullRequestActivity(pullRequests, gitHost)
	mergeWatcher := app.NewGitBoardMergeWatcher(c.Store.GitBoardMergeWatches(), gitHost, push)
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
	gitBoard := app.NewGitBoard(git.Repo{}, gitHost).WithCheckout(c.Worktrees, git.Repo{}, c.Manager).
		WithDiscussions(gitHost, c.Store.GitBoardPublications(), pullRequestActivity).WithMergeWatcher(mergeWatcher)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: httpapi.Bounded(httpapi.NewServer(httpapi.Config{
			Version:                 c.Version,
			Lifecycle:               ctx,
			Monitor:                 hostmonitor.New(),
			RTCSettings:             c.Store.RTCSettings(),
			Token:                   token,
			Static:                  web.Dist(),
			Sessions:                c.Manager,
			Events:                  c.Events,
			Terminals:               terminals,
			Folders:                 app.NewFolders(app.FoldersConfig{Reader: fsys.Reader{}, Home: c.Home}),
			Search:                  c.EventLog,
			SessionSearch:           c.SessionSearch,
			Export:                  c.SessionExport,
			References:              c.SessionRefs,
			Workspace:               c.Workspace,
			Office:                  c.OfficeDocs,
			Trajectory:              c.Trajectory,
			Feedback:                c.Feedback,
			ImagesDir:               filepath.Join(c.DataDir, "images"),
			OfficeDir:               c.OfficeDir,
			ReadWorkspaceAttachment: fsys.ReadWorkspaceFile,
			Complete: app.NewCompleter(app.CompleterConfig{
				Sessions:   c.Store.Sessions(),
				Files:      &fsys.Files{},
				Commands:   c.Runtimes,
				Extensions: c.Extensions,
			}),
			Worktrees:             c.Worktrees,
			NativeMCP:             c.NativeMCP,
			NativePermissionRules: c.NativePermissionRules,
			Extensions:            c.Extensions,
			NativeUsage:           c.NativeUsage,
			NativeRuntimeSettings: c.NativeRuntimeSettings,
			NativeModelSettings:   c.NativeModelSettings,
			NativeCredentials:     c.NativeCredentials,
			NativeWebSettings:     c.NativeWebSettings,
			NativeSkills: httpapi.SkillCatalogFunc(func(_ context.Context, cwd string) ([]app.Skill, error) {
				return nativetools.DiscoverSkills(cwd, c.SkillRoots)
			}),
			ProjectKnowledge:      c.ProjectKnowledge,
			ProjectKnowledgeRuns:  app.NewProjectKnowledgeRuns(c.ProjectKnowledge, c.Manager, c.Worktrees, messageQueue),
			MultiRuns: app.NewMultiRuns(ctx, c.Store.MultiRuns(), c.Manager, c.Worktrees, git.Repo{}, c.Events, fsys.SessionFiles{Root: c.DataDir}).
				WithOfficeAttachments(c.SessionFiles),
			NativeHandoffs: app.NewNativeHandoffs(c.Manager, c.Worktrees, git.Repo{}, c.Store.HandoffSources()).
				WithOfficeAttachments(c.OfficeDir, c.SessionFiles.CopyAvailableOfficeAttachments),
			NativeReviews:           app.NewNativeReviews(ctx, c.Manager, c.Worktrees, c.NativeFactory, c.Store.NativeReviews()).WithPullRequests(pullRequests),
			PullRequests:            pullRequests,
			PullRequestPublications: app.NewPullRequestPublications(pullRequests, c.Store.NativeReviews(), gitHost, c.Store.PullRequestPublications()),
			PullRequestActivity:     pullRequestActivity,
			GitBoard:                gitBoard,
			GitContextSources:       c.Store.GitContextSources(),
			MessageQueue:            messageQueue,
			ScheduledTasks:          scheduledTasks,
			Walkthroughs:            app.NewWalkthroughs(ctx, c.Worktrees, c.NativeFactory.ModelClient(), c.NativeFactory, c.Store.Walkthroughs()).WithPullRequests(pullRequests),
			Push:                    push,
			Presence:                presence,
			RPC:                     httpapi.NewRPCHandler(sdk.NewServer(c.Manager, c.Events, sdk.Options{Version: c.Version, Stateless: true})),
			RequestLog:              os.Stderr,
			Files:                   app.NewSessionFiles(c.Store.Sessions(), fsys.Resolver{}),
			History: app.NewHistory(app.HistoryConfig{
				Repo: c.Store.Sessions(),
				Bus:  c.Events,
				Sources: map[domain.AgentKind]app.TranscriptSource{
					domain.AgentClaude: claude.NewHistory(claudeProjects(c.Home)),
					domain.AgentCodex:  c.CodexFactory,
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

var _ = sqlite.Store{}
