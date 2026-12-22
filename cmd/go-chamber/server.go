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
	"github.com/igorzygin/go-chamber/internal/adapters/hooks"
	"github.com/igorzygin/go-chamber/internal/adapters/hostmonitor"
	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	mcpapi "github.com/igorzygin/go-chamber/internal/adapters/mcp"
	"github.com/igorzygin/go-chamber/internal/adapters/mcpclient"
	"github.com/igorzygin/go-chamber/internal/adapters/oauth"
	"github.com/igorzygin/go-chamber/internal/adapters/sdk"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/adapters/terminalscreen"
	"github.com/igorzygin/go-chamber/internal/adapters/webpush"
	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/app/multirun"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/app/terminal"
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
	rtcSignalingURL := fl.String("rtc-signaling-url", "", "optional external zero-trust rendezvous signaling URL for remote CLI WebRTC")
	rtcSignalingSecret := fl.String("rtc-signaling-secret", "", "optional shared secret for external rendezvous signaling (defaults to server access token)")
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
	var screens terminal.TerminalScreenFactory
	if *terminalV2 {
		screens = terminalscreen.Factory{}
	}
	c, err := buildCore(ctx, opts, func(dataDir, home string, sessions app.SessionRepo) *terminal.Terminals {
		return terminal.NewTerminals(terminal.TerminalsConfig{
			Screens:  screens,
			PTYs:     shellFactory(*useTmux, dataDir),
			Sessions: sessions,
			Home:     home,
			Folders:  fsys.Reader{},
			Shell:    os.Getenv("SHELL"),
		})
	}, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	tokenPath := filepath.Join(c.DataDir, "token")
	token, freshToken, err := tokenFile(tokenPath)
	if err != nil {
		return err
	}

	terminals := c.Terminals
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
		return scheduler.LaunchTask(ctx, c.Manager, task, c.Worktrees)
	}
	scheduledTasks := scheduler.NewScheduledTasks(c.Store.ScheduledTasks(), launchScheduled, c.Events, time.Now).
		WithLoopFiles(fsys.ScheduledLoops{Home: c.Home, Toplevel: (git.Repo{}).Toplevel}).
		WithMessageQueue(messageQueue).WithWorktreeCleanup(scheduler.NewWorktreeCleanupDriver(c.Worktrees))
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
	pullRequests := appgithost.NewPullRequests(c.Manager, git.Repo{}, gitHost)
	pullRequestActivity := appgithost.NewPullRequestActivity(pullRequests, gitHost)
	mergeWatcher := appgithost.NewGitBoardMergeWatcher(c.Store.GitBoardMergeWatches(), gitHost, push)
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
	gitBoard := appgithost.NewGitBoard(git.Repo{}, gitHost).WithCheckout(c.Worktrees, git.Repo{}, c.Manager).
		WithDiscussions(gitHost, c.Store.GitBoardPublications(), pullRequestActivity).WithMergeWatcher(mergeWatcher)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	imagesDir := filepath.Join(c.DataDir, "images")
	multiRuns := multirun.NewMultiRuns(ctx, c.Store.MultiRuns(), c.Manager, c.Worktrees, git.Repo{}, c.Events, fsys.SessionFiles{Root: c.DataDir}).
		WithOfficeAttachments(c.SessionFiles)
	remoteRTC := httpapi.NewRemoteRTCGroup(httpapi.RemoteRTCConfig{
		Version:     c.Version,
		Events:      c.Events,
		Presence:    presence,
		RTCSettings: c.Store.RTCSettings(),
		Lifecycle:   ctx,
	})
	signalingSup := newSignalingSupervisor(ctx, token, *rtcSignalingURL, *rtcSignalingSecret, remoteRTC, os.Stderr)
	defer signalingSup.Stop()
	if initialRTC, err := c.Store.RTCSettings().LoadRTCSettings(ctx); err == nil {
		signalingSup.Apply(initialRTC)
	}
	terminalsGroup := httpapi.NewTerminalsGroup(httpapi.TerminalsConfig{
		Terminals:   terminals,
		RTCSettings: c.Store.RTCSettings(),
		OnRTCSettingsChanged: func(settings domain.RTCSettings) {
			if !settings.Enabled {
				remoteRTC.CancelPeers()
			}
			signalingSup.Apply(settings)
		},
		Lifecycle: ctx,
	})
	srv := &http.Server{
		Handler: httpapi.Bounded(httpapi.NewServerWithGroups(
			httpapi.AuthConfig{
				Token:      token,
				Static:     web.Dist(),
				OAuth:      auth,
				RequestLog: os.Stderr,
			},
			httpapi.NewSessionsGroup(httpapi.SessionsConfig{
				Sessions:          c.Manager,
				Events:            c.Events,
				Worktrees:         c.Worktrees,
				MultiRuns:         multiRuns,
				GitContextSources: c.Store.GitContextSources(),
				MessageQueue:      messageQueue,
				History: app.NewHistory(app.HistoryConfig{
					Repo: c.Store.Sessions(),
					Bus:  c.Events,
					Sources: map[domain.AgentKind]app.TranscriptSource{
						domain.AgentClaude: claude.NewHistory(claudeProjects(c.Home)),
						domain.AgentCodex:  c.CodexFactory,
					},
				}),
				Search:        c.EventLog,
				SessionSearch: c.SessionSearch,
				Complete: app.NewCompleter(app.CompleterConfig{
					Sessions:   c.Store.Sessions(),
					Files:      &fsys.Files{},
					Commands:   c.Runtimes,
					Extensions: c.Extensions,
				}),
				Export:     c.SessionExport,
				References: c.SessionRefs,
				Trajectory: c.Trajectory,
				Feedback:   c.Feedback,
				ImagesDir:  imagesDir,
			}),
			httpapi.NewNativeGroup(httpapi.NativeConfig{
				Sessions:       c.Manager,
				ImagesDir:      imagesDir,
				NativeMCP:      c.NativeMCP,
				NativeMCPOAuth: c.NativeMCPOAuth,
				NativeMCPInspector: func(callCtx context.Context, cfg domain.MCPConnection, cwd string) any {
					return mcpclient.Inspect(callCtx, cfg, cwd, c.NativeMCPOAuth)
				},
				NativeLSP:             c.NativeLSP,
				NativePermissionRules: c.NativePermissionRules,
				Extensions:            c.Extensions,
				NativeUsage:           c.NativeUsage,
				NativeRuntimeSettings: c.NativeRuntimeSettings,
				NativeCompaction:      c.NativeCompaction,
				NativeHooks:           c.NativeHooks,
				NativeHookTester: func(callCtx context.Context, hook domain.PresetHook, cwd, toolName string) any {
					return hooks.Test(callCtx, hook, cwd, toolName)
				},
				NativeSessionSettings: c.NativeSessionSettings,
				NativeModelSettings:   c.NativeModelSettings,
				NativeCredentials:     c.NativeCredentials,
				NativeWebSettings:     c.NativeWebSettings,
				NativeSkills:          c.SkillService,
				ProjectRoot:           git.Repo{}.ProjectRoot,
				NativeHandoffs: nativecore.NewNativeHandoffs(c.Manager, c.Worktrees, git.Repo{}, c.Store.HandoffSources()).
					WithOfficeAttachments(c.OfficeDir, c.SessionFiles.CopyAvailableOfficeAttachments),
				TeamBoards: c.TeamBoards,
				AgentPages: c.AgentPages,
			}),
			httpapi.NewGitBoardGroup(httpapi.GitBoardConfig{
				Sessions:                c.Manager,
				Extensions:              c.Extensions,
				Worktrees:               c.Worktrees,
				Walkthroughs:            review.NewWalkthroughs(ctx, c.Worktrees, c.NativeFactory.ModelClient(), c.NativeFactory, c.Store.Walkthroughs()).WithPullRequests(pullRequests),
				NativeReviews:           review.NewNativeReviews(ctx, c.Manager, c.Worktrees, c.NativeFactory, c.Store.NativeReviews()).WithPullRequests(pullRequests),
				PullRequests:            pullRequests,
				PullRequestPublications: appgithost.NewPullRequestPublications(pullRequests, c.Store.NativeReviews(), gitHost, c.Store.PullRequestPublications()),
				PullRequestActivity:     pullRequestActivity,
				GitBoard:                gitBoard,
				GitContextSources:       c.Store.GitContextSources(),
			}),
			httpapi.NewKnowledgeGroup(httpapi.KnowledgeConfig{
				ProjectKnowledge:     c.ProjectKnowledge,
				ProjectKnowledgeRuns: knowledge.NewProjectKnowledgeRuns(c.ProjectKnowledge, c.Manager, c.Worktrees, messageQueue),
			}),
			httpapi.NewMultiRunGroup(httpapi.MultiRunConfig{
				MultiRuns: multiRuns,
			}),
			httpapi.NewSchedulerGroup(httpapi.SchedulerConfig{
				ScheduledTasks: scheduledTasks,
			}),
			terminalsGroup,
			httpapi.NewWorkspaceGroup(httpapi.WorkspaceConfig{
				Sessions:                c.Manager,
				Folders:                 app.NewFolders(app.FoldersConfig{Reader: fsys.Reader{}, Home: c.Home}),
				Files:                   sessionio.NewSessionFiles(c.Store.Sessions(), fsys.Resolver{}),
				Workspace:               c.Workspace,
				Office:                  c.OfficeDocs,
				DevPreview:              app.NewDevPreviewRegistry(c.Store.Sessions()),
				ImagesDir:               imagesDir,
				OfficeDir:               c.OfficeDir,
				ReadWorkspaceAttachment: fsys.ReadWorkspaceFile,
			}),
			httpapi.NewSystemGroup(httpapi.SystemConfig{
				Version:   c.Version,
				Monitor:   hostmonitor.New(),
				Events:    c.Events,
				Sessions:  c.Manager,
				Terminals: terminals,
				CLIEnv:    c.CLIEnv,
				Push:      push,
				Presence:  presence,
				MCP:       mcp.Handler(),
				RPC:       httpapi.NewRPCHandler(sdk.NewServer(c.Manager, c.Events, sdk.Options{Version: c.Version, Stateless: true})),
				OAuth:     auth,
				RTCStats:  terminalsGroup.RTCDiagnostics,
			}),
			remoteRTC,
		)),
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
