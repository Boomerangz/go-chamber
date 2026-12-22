package httpapi

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/app/multirun"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/app/terminal"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// RouteGroup mounts one bounded-context slice of HTTP routes onto mux.
type RouteGroup interface {
	Name() string
	Mount(mux *http.ServeMux)
}

// AuthConfig configures transport authentication, CSRF, SPA static fallback,
// and optional request logging for NewServerWithGroups.
type AuthConfig struct {
	Token      string
	Static     fs.FS
	OAuth      OAuth
	RequestLog io.Writer
}

// NewServerWithGroups builds an authenticated HTTP handler from independent
// bounded-context RouteGroups, mounting /api/ 404 and SPA fallbacks last.
func NewServerWithGroups(authCfg AuthConfig, groups ...RouteGroup) http.Handler {
	if authCfg.Token == "" {
		panic("httpapi: empty token")
	}
	mux := http.NewServeMux()
	for _, g := range groups {
		if g != nil {
			g.Mount(mux)
		}
	}
	mux.HandleFunc("/api/", http.NotFound)
	if authCfg.Static != nil {
		mux.Handle("/", spaHandler(authCfg.Static))
	}
	var h http.Handler = &auth{token: []byte(authCfg.Token), next: mux, oauth: authCfg.OAuth}
	if authCfg.RequestLog != nil {
		h = &requestLog{out: authCfg.RequestLog, next: h}
	}
	return h
}

// SessionsConfig holds dependencies for the sessions RouteGroup.
type SessionsConfig struct {
	Sessions          Sessions
	Events            *hub.Hub
	Worktrees         Worktrees
	MultiRuns         *multirun.MultiRuns
	GitContextSources githost.GitContextSourceReader
	MessageQueue      *app.MessageQueue
	History           HistoryService
	Search            MessageSearch
	SessionSearch     sessionio.SessionSearch
	Complete          Completer
	Export            *sessionio.SessionExport
	References        *sessionio.SessionReferences
	Trajectory        *sessionio.Trajectory
	Feedback          *knowledge.Feedback
	ImagesDir         string
}

type sessionsGroup struct{ cfg SessionsConfig }

func NewSessionsGroup(cfg SessionsConfig) RouteGroup { return sessionsGroup{cfg: cfg} }

func (g sessionsGroup) Name() string { return "sessions" }

func (g sessionsGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux: mux,
		cfg: Config{
			Sessions:          g.cfg.Sessions,
			Events:            g.cfg.Events,
			Worktrees:         g.cfg.Worktrees,
			MultiRuns:         g.cfg.MultiRuns,
			GitContextSources: g.cfg.GitContextSources,
			MessageQueue:      g.cfg.MessageQueue,
			History:           g.cfg.History,
			Search:            g.cfg.Search,
			SessionSearch:     g.cfg.SessionSearch,
			Complete:          g.cfg.Complete,
			Export:            g.cfg.Export,
			References:        g.cfg.References,
			Trajectory:        g.cfg.Trajectory,
			Feedback:          g.cfg.Feedback,
			ImagesDir:         g.cfg.ImagesDir,
		},
	}
	s.sessionCoreRoutes()
	s.renameSessionRoutes()
	s.pinRoutes()
	s.seenRoutes()
	s.archiveRoutes()
	s.historyRoutes()
	s.messageQueueRoutes()
	s.completeRoutes()
	s.exportRoutes()
	s.referenceRoutes()
	s.trajectoryRoutes()
	s.feedbackRoutes()
	if s.cfg.Search != nil {
		mux.HandleFunc("GET /api/search", s.searchMessages)
	}
	mux.HandleFunc("GET /api/sessions/{id}/search", s.searchSession)
}

// NativeConfig holds dependencies for the native runtime RouteGroup.
type NativeConfig struct {
	Sessions              Sessions
	ImagesDir             string
	NativeMCP             *nativecore.NativeMCPSettings
	NativeMCPOAuth        MCPOAuthService
	NativeMCPInspector    NativeMCPInspector
	NativeLSP             *nativecore.NativeLSPSettings
	NativePermissionRules *nativecore.NativePermissionRules
	Extensions            *extensions.Extensions
	NativeUsage           *nativecore.NativeUsage
	NativeRuntimeSettings *nativecore.NativeRuntimeSettings
	NativeCompaction      *nativecore.NativeCompactionSettings
	NativeHooks           *nativecore.NativeHooksSettings
	NativeHookTester      NativeHookTester
	NativeSessionSettings *nativecore.NativeSessionSettings
	NativeModelSettings   *nativecore.NativeModelSettings
	NativeCredentials     *nativecore.NativeCredentials
	NativeWebSettings     *nativecore.NativeWebSettings
	NativeSkills          extensions.SkillCatalog
	ProjectRoot           func(context.Context, string) (string, error)
	NativeHandoffs        NativeHandoffLauncher
	TeamBoards            *nativecore.TeamBoards
	AgentPages            *nativecore.AgentPages
}

type nativeGroup struct{ cfg NativeConfig }

func NewNativeGroup(cfg NativeConfig) RouteGroup { return nativeGroup{cfg: cfg} }

func (g nativeGroup) Name() string { return "native" }

func (g nativeGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux: mux,
		cfg: Config{
			Sessions:              g.cfg.Sessions,
			ImagesDir:             g.cfg.ImagesDir,
			NativeMCP:             g.cfg.NativeMCP,
			NativeMCPOAuth:        g.cfg.NativeMCPOAuth,
			NativeMCPInspector:    g.cfg.NativeMCPInspector,
			NativeLSP:             g.cfg.NativeLSP,
			NativePermissionRules: g.cfg.NativePermissionRules,
			Extensions:            g.cfg.Extensions,
			NativeUsage:           g.cfg.NativeUsage,
			NativeRuntimeSettings: g.cfg.NativeRuntimeSettings,
			NativeCompaction:      g.cfg.NativeCompaction,
			NativeHooks:           g.cfg.NativeHooks,
			NativeHookTester:      g.cfg.NativeHookTester,
			NativeSessionSettings: g.cfg.NativeSessionSettings,
			NativeModelSettings:   g.cfg.NativeModelSettings,
			NativeCredentials:     g.cfg.NativeCredentials,
			NativeWebSettings:     g.cfg.NativeWebSettings,
			NativeSkills:          g.cfg.NativeSkills,
			ProjectRoot:           g.cfg.ProjectRoot,
			NativeHandoffs:        g.cfg.NativeHandoffs,
			TeamBoards:            g.cfg.TeamBoards,
			AgentPages:            g.cfg.AgentPages,
		},
	}
	if s.cfg.Sessions != nil {
		if goals, ok := s.cfg.Sessions.(nativeGoalSessions); ok {
			mux.HandleFunc("POST /api/sessions/{id}/goal", s.changeNativeGoal(goals))
		}
		if tasks, ok := s.cfg.Sessions.(nativeDelegationSessions); ok {
			mux.HandleFunc("POST /api/sessions/{id}/delegate", s.delegateNative(tasks))
		}
	}
	s.nativeMCPRoutes()
	s.nativeLSPRoutes()
	s.nativePermissionRoutes()
	s.agentPresetRoutes()
	s.nativeSkillRoutes()
	s.nativeWebSettingsRoutes()
	s.nativeJobRoutes()
	s.nativeUsageRoutes()
	s.nativeRuntimeSettingsRoutes()
	s.nativeSettingsRoutes()
	s.nativeModelSettingsRoutes()
	s.nativeCredentialsRoutes()
	s.nativeHandoffRoutes()
	s.teamBoardRoutes()
	s.agentPageRoutes()
}

// GitBoardConfig holds dependencies for the gitboard/review/worktree RouteGroup.
type GitBoardConfig struct {
	Sessions                Sessions
	Extensions              *extensions.Extensions
	Worktrees               Worktrees
	Walkthroughs            *review.Walkthroughs
	NativeReviews           *review.NativeReviews
	PullRequests            *githost.PullRequests
	PullRequestPublications *githost.PullRequestPublications
	PullRequestActivity     *githost.PullRequestActivity
	GitBoard                *githost.GitBoard
	GitContextSources       githost.GitContextSourceReader
}

type gitBoardGroup struct{ cfg GitBoardConfig }

func NewGitBoardGroup(cfg GitBoardConfig) RouteGroup { return gitBoardGroup{cfg: cfg} }

func (g gitBoardGroup) Name() string { return "gitboard" }

func (g gitBoardGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux: mux,
		cfg: Config{
			Sessions:                g.cfg.Sessions,
			Extensions:              g.cfg.Extensions,
			Worktrees:               g.cfg.Worktrees,
			Walkthroughs:            g.cfg.Walkthroughs,
			NativeReviews:           g.cfg.NativeReviews,
			PullRequests:            g.cfg.PullRequests,
			PullRequestPublications: g.cfg.PullRequestPublications,
			PullRequestActivity:     g.cfg.PullRequestActivity,
			GitBoard:                g.cfg.GitBoard,
			GitContextSources:       g.cfg.GitContextSources,
		},
	}
	if s.cfg.Sessions != nil && s.cfg.GitContextSources != nil {
		mux.HandleFunc("GET /api/sessions/{id}/context-sources", s.sessionGitContextSources)
	}
	s.worktreeRoutes()
	s.walkthroughRoutes()
	s.nativeReviewRoutes()
	s.gitBoardRoutes()
}

// KnowledgeConfig holds dependencies for the project knowledge RouteGroup.
type KnowledgeConfig struct {
	ProjectKnowledge     *knowledge.ProjectKnowledge
	ProjectKnowledgeRuns *knowledge.ProjectKnowledgeRuns
}

type knowledgeGroup struct{ cfg KnowledgeConfig }

func NewKnowledgeGroup(cfg KnowledgeConfig) RouteGroup { return knowledgeGroup{cfg: cfg} }

func (g knowledgeGroup) Name() string { return "knowledge" }

func (g knowledgeGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux: mux,
		cfg: Config{
			ProjectKnowledge:     g.cfg.ProjectKnowledge,
			ProjectKnowledgeRuns: g.cfg.ProjectKnowledgeRuns,
		},
	}
	s.projectKnowledgeRoutes()
}

// MultiRunConfig holds dependencies for the multi-run/fusion RouteGroup.
type MultiRunConfig struct {
	MultiRuns *multirun.MultiRuns
}

type multiRunGroup struct{ cfg MultiRunConfig }

func NewMultiRunGroup(cfg MultiRunConfig) RouteGroup { return multiRunGroup{cfg: cfg} }

func (g multiRunGroup) Name() string { return "multirun" }

func (g multiRunGroup) Mount(mux *http.ServeMux) {
	s := &server{mux: mux, cfg: Config{MultiRuns: g.cfg.MultiRuns}}
	s.multiRunRoutes()
}

// SchedulerConfig holds dependencies for the scheduled tasks/loops RouteGroup.
type SchedulerConfig struct {
	ScheduledTasks *scheduler.ScheduledTasks
}

type schedulerGroup struct{ cfg SchedulerConfig }

func NewSchedulerGroup(cfg SchedulerConfig) RouteGroup { return schedulerGroup{cfg: cfg} }

func (g schedulerGroup) Name() string { return "scheduler" }

func (g schedulerGroup) Mount(mux *http.ServeMux) {
	s := &server{mux: mux, cfg: Config{ScheduledTasks: g.cfg.ScheduledTasks}}
	s.scheduledTaskRoutes()
}

// TerminalsConfig holds dependencies for the terminals & WebRTC RouteGroup.
type TerminalsConfig struct {
	Terminals            Terminals
	RTCSettings          terminal.RTCSettingsRepo
	OnRTCSettingsChanged func(domain.RTCSettings)
	Lifecycle            context.Context
}

// TerminalsGroup mounts terminal REST/WS/v2/history and WebRTC routes and
// exposes live RTC diagnostics for the system RouteGroup.
type TerminalsGroup struct {
	srv *server
}

func NewTerminalsGroup(cfg TerminalsConfig) *TerminalsGroup {
	return &TerminalsGroup{
		srv: &server{
			cfg: Config{
				Terminals:            cfg.Terminals,
				RTCSettings:          cfg.RTCSettings,
				OnRTCSettingsChanged: cfg.OnRTCSettingsChanged,
				Lifecycle:            cfg.Lifecycle,
			},
			started:  time.Now(),
			rtcSlots: make(chan struct{}, 64),
		},
	}
}

func (g *TerminalsGroup) Name() string { return "terminals" }

func (g *TerminalsGroup) Mount(mux *http.ServeMux) {
	g.srv.mux = mux
	g.srv.terminalCoreRoutes()
	g.srv.renameTerminalRoutes()
	g.srv.terminalHistoryRoutes()
	g.srv.rtcRoutes()
}

// RTCDiagnostics returns a snapshot of active WebRTC terminal diagnostics.
func (g *TerminalsGroup) RTCDiagnostics() []RTCDiagnostic {
	if g == nil || g.srv == nil {
		return nil
	}
	return g.srv.rtcStats.snapshot()
}

// WorkspaceConfig holds dependencies for files, preview, office, images, and folders.
type WorkspaceConfig struct {
	Sessions                Sessions
	Folders                 Folders
	Files                   SessionFiles
	Workspace               *sessionio.WorkspaceBrowser
	Office                  *sessionio.OfficeDocuments
	DevPreview              DevPreview
	ImagesDir               string
	OfficeDir               string
	ReadWorkspaceAttachment func(ctx context.Context, cwd, path string, limit int) ([]byte, error)
}

type workspaceGroup struct{ cfg WorkspaceConfig }

func NewWorkspaceGroup(cfg WorkspaceConfig) RouteGroup { return workspaceGroup{cfg: cfg} }

func (g workspaceGroup) Name() string { return "workspace" }

func (g workspaceGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux: mux,
		cfg: Config{
			Sessions:                g.cfg.Sessions,
			Folders:                 g.cfg.Folders,
			Files:                   g.cfg.Files,
			Workspace:               g.cfg.Workspace,
			Office:                  g.cfg.Office,
			DevPreview:              g.cfg.DevPreview,
			ImagesDir:               g.cfg.ImagesDir,
			OfficeDir:               g.cfg.OfficeDir,
			ReadWorkspaceAttachment: g.cfg.ReadWorkspaceAttachment,
		},
	}
	if s.cfg.Folders != nil {
		mux.HandleFunc("GET /api/folders", s.listFolders)
	}
	s.fileRoutes()
	s.workspaceRoutes()
	s.devPreviewRoutes()
	s.officeRoutes()
	s.imageRoutes()
}

// SystemConfig holds dependencies for health, WS, diagnostics, push, MCP, RPC, OAuth, and CLI env settings.
type SystemConfig struct {
	Version   string
	Monitor   app.ServerMonitor
	Events    *hub.Hub
	Sessions  Sessions
	Terminals Terminals
	CLIEnv    *app.CLIEnvSettings
	Push      PushSubscriptions
	Presence  PresenceTracker
	MCP       http.Handler
	RPC       http.Handler
	OAuth     OAuth
	RTCStats  func() []RTCDiagnostic
}

type systemGroup struct {
	cfg     SystemConfig
	started time.Time
}

func NewSystemGroup(cfg SystemConfig) RouteGroup {
	return &systemGroup{cfg: cfg, started: time.Now()}
}

func (g *systemGroup) Name() string { return "system" }

func (g *systemGroup) Mount(mux *http.ServeMux) {
	s := &server{
		mux:        mux,
		started:    g.started,
		rtcStatsFn: g.cfg.RTCStats,
		cfg: Config{
			Version:   g.cfg.Version,
			Monitor:   g.cfg.Monitor,
			Events:    g.cfg.Events,
			Sessions:  g.cfg.Sessions,
			Terminals: g.cfg.Terminals,
			CLIEnv:    g.cfg.CLIEnv,
			Push:      g.cfg.Push,
			Presence:  g.cfg.Presence,
			MCP:       g.cfg.MCP,
			RPC:       g.cfg.RPC,
			OAuth:     g.cfg.OAuth,
		},
	}
	mux.HandleFunc("GET /api/health", s.health)
	if s.cfg.Events != nil {
		mux.HandleFunc("GET /api/ws", s.websocket)
	}
	s.diagnosticsRoutes()
	mux.HandleFunc("GET /api/server", s.serverMetrics)
	s.cliEnvRoutes()
	s.pushRoutes()
	if s.cfg.MCP != nil {
		mux.Handle("/api/mcp", s.cfg.MCP)
	}
	if s.cfg.RPC != nil {
		mux.Handle("POST /api/rpc", s.cfg.RPC)
	}
	if s.cfg.OAuth != nil {
		mux.Handle("/.well-known/", s.cfg.OAuth)
		mux.Handle("/oauth/", s.cfg.OAuth)
	}
}
