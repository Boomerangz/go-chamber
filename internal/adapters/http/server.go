// Package httpapi is the HTTP adapter: REST/WS API and the embedded web UI.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/hub"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/extensions"
	"github.com/igorzygin/dsx/internal/app/githost"
	"github.com/igorzygin/dsx/internal/app/knowledge"
	"github.com/igorzygin/dsx/internal/app/multirun"
	"github.com/igorzygin/dsx/internal/app/nativecore"
	"github.com/igorzygin/dsx/internal/app/review"
	"github.com/igorzygin/dsx/internal/app/scheduler"
	"github.com/igorzygin/dsx/internal/app/sessionio"
	"github.com/igorzygin/dsx/internal/app/terminal"
	"github.com/igorzygin/dsx/internal/domain"
)

// CookieName holds the access token after a ?token= login.
const CookieName = "gc_token"

type Config struct {
	NativeHandoffs NativeHandoffLauncher
	// Version identifies the served build, unchanged by a process restart.
	Version string
	Monitor app.ServerMonitor
	// Lifecycle closes direct peer connections when the application shuts down.
	Lifecycle            context.Context
	RTCSettings          terminal.RTCSettingsRepo
	OnRTCSettingsChanged func(domain.RTCSettings)
	// Token is the single-user access token; required.
	Token string
	// Static is the built web UI (index.html at the root).
	Static fs.FS
	// Sessions serves the session REST API when non-nil.
	Sessions Sessions
	// Events is the live event hub for WebSocket and replay when non-nil.
	Events *hub.Hub
	// Terminals serves shells over REST and a binary WebSocket when non-nil.
	Terminals Terminals
	// Folders lists server directories for the folder picker when non-nil.
	Folders Folders
	// Search finds sessions by message text when non-nil.
	Search        MessageSearch
	SessionSearch sessionio.SessionSearch
	// Export exports sessions as ZIP or Markdown when non-nil.
	Export *sessionio.SessionExport
	// References resolves and lists session reference candidates when non-nil.
	References *sessionio.SessionReferences
	// Workspace browses and previews workspace files when non-nil.
	Workspace *sessionio.WorkspaceBrowser
	// Office renders/converts Office documents when non-nil.
	Office *sessionio.OfficeDocuments
	// Trajectory serves turn-by-turn execution logs when non-nil.
	Trajectory *sessionio.Trajectory
	// Feedback stores owner ratings and notes when non-nil.
	Feedback *knowledge.Feedback
	// TeamBoards serves shared Native agent tree task boards when non-nil.
	TeamBoards *nativecore.TeamBoards
	// AgentPages serves interactive sandboxed Agent Pages when non-nil.
	AgentPages *nativecore.AgentPages
	// Complete suggests files and commands for the composer when non-nil.
	Complete Completer
	// ImagesDir stores images attached to messages when non-empty.
	ImagesDir               string
	OfficeDir               string
	ReadWorkspaceAttachment func(ctx context.Context, cwd, path string, limit int) ([]byte, error)
	// Worktrees creates worktree sessions and serves the diff panel when non-nil.
	Worktrees               Worktrees
	Walkthroughs            *review.Walkthroughs
	NativeReviews           *review.NativeReviews
	PullRequests            *githost.PullRequests
	PullRequestPublications *githost.PullRequestPublications
	PullRequestActivity     *githost.PullRequestActivity
	GitBoard                *githost.GitBoard
	GitContextSources       githost.GitContextSourceReader
	MessageQueue            *app.MessageQueue
	NativeMCP               *nativecore.NativeMCPSettings
	NativeMCPOAuth          MCPOAuthService
	NativeMCPInspector      NativeMCPInspector
	NativeLSP               *nativecore.NativeLSPSettings
	DevPreview              DevPreview
	NativePermissionRules   *nativecore.NativePermissionRules
	Extensions              *extensions.Extensions
	NativeUsage             *nativecore.NativeUsage
	NativeRuntimeSettings   *nativecore.NativeRuntimeSettings
	NativeCompaction        *nativecore.NativeCompactionSettings
	NativeHooks             *nativecore.NativeHooksSettings
	NativeHookTester        NativeHookTester
	NativeSessionSettings   *nativecore.NativeSessionSettings
	NativeModelSettings     *nativecore.NativeModelSettings
	NativeCredentials       *nativecore.NativeCredentials
	NativeWebSettings       *nativecore.NativeWebSettings
	NativeSkills            extensions.SkillCatalog
	ProjectRoot             func(context.Context, string) (string, error)
	ProjectKnowledge        *knowledge.ProjectKnowledge
	ProjectKnowledgeRuns    *knowledge.ProjectKnowledgeRuns
	MultiRuns               *multirun.MultiRuns
	ScheduledTasks          *scheduler.ScheduledTasks
	// History lists and imports sessions recorded outside dsx when non-nil.
	History HistoryService
	// Push registers browsers for notifications when non-nil.
	Push   PushSubscriptions
	CLIEnv *app.CLIEnvSettings
	// Files serves files agents mention inside their session folder when non-nil.
	Files SessionFiles
	// Presence learns where the owner is from the event socket when non-nil.
	Presence PresenceTracker
	// MCP serves the MCP endpoint at /api/mcp when non-nil.
	MCP http.Handler
	// RPC serves the stateless JSON-RPC 2.0 SDK endpoint at POST /api/rpc when non-nil.
	RPC http.Handler
	// OAuth lets clients that only speak OAuth reach MCP when non-nil.
	OAuth OAuth
	// RequestLog receives a line per MCP and OAuth request when non-nil.
	RequestLog io.Writer
}

// OAuth is an authorization server whose tokens open the MCP endpoint only.
type OAuth interface {
	// ServeHTTP serves /.well-known/oauth-* and /oauth/*.
	http.Handler
	// Public reports whether clients reach path without the owner's login.
	Public(path string) bool
	// Valid reports whether r carries a live token for what it asks.
	Valid(r *http.Request) bool
	// Challenge is the WWW-Authenticate value pointing at the metadata.
	Challenge(r *http.Request) string
}

type server struct {
	cfg          Config
	mux          *http.ServeMux
	started      time.Time
	rtcSlots     chan struct{}
	rtcStats     rtcDiagnostics
	rtcStatsFn   func() []RTCDiagnostic
	rtcLifecycle rtcLifecycle
}

func (s *server) rtcSnapshot() []RTCDiagnostic {
	if s.rtcStatsFn != nil {
		return s.rtcStatsFn()
	}
	return s.rtcStats.snapshot()
}

// NewServer composes all 9 HTTP RouteGroups from a flat Config. Prefer
// NewServerWithGroups with per-subdomain configs in composition roots and tests.
func NewServer(cfg Config) http.Handler {
	var remoteRTC *RemoteRTCGroup
	if cfg.RTCSettings != nil {
		remoteRTC = NewRemoteRTCGroup(RemoteRTCConfig{
			Version:     cfg.Version,
			Events:      cfg.Events,
			Presence:    cfg.Presence,
			RTCSettings: cfg.RTCSettings,
			Lifecycle:   cfg.Lifecycle,
		})
	}
	onRTCChanged := cfg.OnRTCSettingsChanged
	if remoteRTC != nil {
		prev := onRTCChanged
		onRTCChanged = func(settings domain.RTCSettings) {
			if !settings.Enabled {
				remoteRTC.CancelPeers()
			}
			if prev != nil {
				prev(settings)
			}
		}
	}
	terminalsGroup := NewTerminalsGroup(TerminalsConfig{
		Terminals:            cfg.Terminals,
		RTCSettings:          cfg.RTCSettings,
		OnRTCSettingsChanged: onRTCChanged,
		Lifecycle:            cfg.Lifecycle,
	})
	groups := []RouteGroup{
		NewSessionsGroup(SessionsConfig{
			Sessions:          cfg.Sessions,
			Events:            cfg.Events,
			Worktrees:         cfg.Worktrees,
			MultiRuns:         cfg.MultiRuns,
			GitContextSources: cfg.GitContextSources,
			MessageQueue:      cfg.MessageQueue,
			History:           cfg.History,
			Search:            cfg.Search,
			SessionSearch:     cfg.SessionSearch,
			Complete:          cfg.Complete,
			Export:            cfg.Export,
			References:        cfg.References,
			Trajectory:        cfg.Trajectory,
			Feedback:          cfg.Feedback,
			ImagesDir:         cfg.ImagesDir,
		}),
		NewNativeGroup(NativeConfig{
			Sessions:              cfg.Sessions,
			ImagesDir:             cfg.ImagesDir,
			NativeMCP:             cfg.NativeMCP,
			NativeMCPOAuth:        cfg.NativeMCPOAuth,
			NativeMCPInspector:    cfg.NativeMCPInspector,
			NativeLSP:             cfg.NativeLSP,
			NativePermissionRules: cfg.NativePermissionRules,
			Extensions:            cfg.Extensions,
			NativeUsage:           cfg.NativeUsage,
			NativeRuntimeSettings: cfg.NativeRuntimeSettings,
			NativeCompaction:      cfg.NativeCompaction,
			NativeHooks:           cfg.NativeHooks,
			NativeHookTester:      cfg.NativeHookTester,
			NativeSessionSettings: cfg.NativeSessionSettings,
			NativeModelSettings:   cfg.NativeModelSettings,
			NativeCredentials:     cfg.NativeCredentials,
			NativeWebSettings:     cfg.NativeWebSettings,
			NativeSkills:          cfg.NativeSkills,
			ProjectRoot:           cfg.ProjectRoot,
			NativeHandoffs:        cfg.NativeHandoffs,
			TeamBoards:            cfg.TeamBoards,
			AgentPages:            cfg.AgentPages,
		}),
		NewGitBoardGroup(GitBoardConfig{
			Sessions:                cfg.Sessions,
			Extensions:              cfg.Extensions,
			Worktrees:               cfg.Worktrees,
			Walkthroughs:            cfg.Walkthroughs,
			NativeReviews:           cfg.NativeReviews,
			PullRequests:            cfg.PullRequests,
			PullRequestPublications: cfg.PullRequestPublications,
			PullRequestActivity:     cfg.PullRequestActivity,
			GitBoard:                cfg.GitBoard,
			GitContextSources:       cfg.GitContextSources,
		}),
		NewKnowledgeGroup(KnowledgeConfig{
			ProjectKnowledge:     cfg.ProjectKnowledge,
			ProjectKnowledgeRuns: cfg.ProjectKnowledgeRuns,
		}),
		NewMultiRunGroup(MultiRunConfig{
			MultiRuns: cfg.MultiRuns,
		}),
		NewSchedulerGroup(SchedulerConfig{
			ScheduledTasks: cfg.ScheduledTasks,
		}),
		terminalsGroup,
		NewWorkspaceGroup(WorkspaceConfig{
			Sessions:                cfg.Sessions,
			Folders:                 cfg.Folders,
			Files:                   cfg.Files,
			Workspace:               cfg.Workspace,
			Office:                  cfg.Office,
			DevPreview:              cfg.DevPreview,
			ImagesDir:               cfg.ImagesDir,
			OfficeDir:               cfg.OfficeDir,
			ReadWorkspaceAttachment: cfg.ReadWorkspaceAttachment,
		}),
		NewSystemGroup(SystemConfig{
			Version:   cfg.Version,
			Monitor:   cfg.Monitor,
			Events:    cfg.Events,
			Sessions:  cfg.Sessions,
			Terminals: cfg.Terminals,
			CLIEnv:    cfg.CLIEnv,
			Push:      cfg.Push,
			Presence:  cfg.Presence,
			MCP:       cfg.MCP,
			RPC:       cfg.RPC,
			OAuth:     cfg.OAuth,
			RTCStats:  terminalsGroup.RTCDiagnostics,
		}),
	}
	if remoteRTC != nil {
		groups = append(groups, remoteRTC)
	}
	return NewServerWithGroups(
		AuthConfig{
			Token:      cfg.Token,
			Static:     cfg.Static,
			OAuth:      cfg.OAuth,
			RequestLog: cfg.RequestLog,
		},
		groups...,
	)
}

type auth struct {
	token []byte
	next  http.Handler
	oauth OAuth
}

func (a *auth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query(); q.Has("token") {
		a.login(w, r, q.Get("token"))
		return
	}
	// OAuth clients are servers: they log in with codes and bearers, which a
	// page elsewhere cannot ride on as it would on the cookie.
	if a.oauth != nil && a.oauth.Public(r.URL.Path) {
		a.next.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/native/mcp/") && strings.HasSuffix(r.URL.Path, "/oauth/callback") {
		a.next.ServeHTTP(w, r)
		return
	}
	// Sandboxed preview iframes run with opaque origin ("null"), so proxy routes
	// rely on the unguessable 128-bit targetId capability validated by DevPreview.Lookup
	// rather than SameSite=Strict cookies or Origin header matching.
	if strings.HasPrefix(r.URL.Path, "/api/preview-proxy/") {
		a.next.ServeHTTP(w, r)
		return
	}
	if a.oauth != nil && r.URL.Path == "/api/mcp" && !a.authorized(r) {
		if !a.oauth.Valid(r) {
			w.Header().Set("WWW-Authenticate", a.oauth.Challenge(r))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		a.next.ServeHTTP(w, r)
		return
	}
	if !safeMethod(r.Method) && !sameOrigin(r) {
		http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/login" {
		a.loginForm(w, r)
		return
	}
	if safeMethod(r.Method) && publicFiles[r.URL.Path] {
		if r.URL.Path == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		a.next.ServeHTTP(w, r)
		return
	}
	if !a.authorized(r) {
		if strings.HasPrefix(r.URL.Path, "/api/") || !safeMethod(r.Method) {
			http.Error(w, "unauthorized: open the URL with ?token= printed at startup", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			// A link from another site carries no Strict cookie: look again
			// from here, where it does, before asking for the token.
			lookAgain(w, localPath(r.URL.RequestURI()))
			return
		}
		loginPage(w, localPath(r.URL.RequestURI()), false)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/logout" {
		http.SetCookie(w, &http.Cookie{Name: CookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.next.ServeHTTP(w, r)
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin rejects requests a browser sends on behalf of another origin.
// SameSite cookies don't cover this: every port on localhost is the same
// site, so a page on another local port would otherwise act as the user.
// Clients without Origin/Sec-Fetch-Site headers (curl) are not browsers.
// X-Forwarded-Host is trusted because a cross-origin page can't set it
// without a CORS preflight, which this server never grants.
func sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" {
			return false
		}
		return u.Host == r.Host || u.Host == r.Header.Get("X-Forwarded-Host")
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-site", "cross-site":
		return false
	}
	return true
}

func (a *auth) login(w http.ResponseWriter, r *http.Request, token string) {
	q := r.URL.Query()
	q.Del("token")
	target := r.URL.Path
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}
	if !a.valid(token) {
		if strings.HasPrefix(r.URL.Path, "/api/") || !safeMethod(r.Method) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// The same page as a wrong token typed into the form.
		loginPage(w, localPath(target), true)
		return
	}
	setTokenCookie(w, r, token)
	http.Redirect(w, r, localPath(target), http.StatusFound)
}

// loginForm handles the token typed into the login page.
func (a *auth) loginForm(w http.ResponseWriter, r *http.Request) {
	next := localPath(r.PostFormValue("next"))
	if !a.valid(r.PostFormValue("token")) {
		loginPage(w, next, true)
		return
	}
	setTokenCookie(w, r, r.PostFormValue("token"))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// cookieMaxAge keeps the login across browser restarts; the token itself
// never expires, so the cookie is only as long-lived as the device is trusted.
const cookieMaxAge = 365 * 24 * 3600

func setTokenCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: token, Path: "/", MaxAge: cookieMaxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// localPath keeps redirects on this server: anything but an absolute path
// (including //host and /\host, which browsers treat as other sites) becomes /.
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return "/"
	}
	return p
}

var loginTemplate = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>DSX · sign in</title>
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<style>
/* the app's sheet, ink and faces (web/src/index.css), kept by hand: this
   page is served before the app's own stylesheet may be fetched */
:root{color-scheme:light;--paper:#f3f3f1;--ink:#16171a;--ink-2:#45474d;--ink-3:#66686e;--rule-strong:#8c8c86;--act:#2433d6;--act-ink:#ffffff;--act-ring:rgba(36,51,214,.55);--bad:#b3261e;
--font-ui:-apple-system,BlinkMacSystemFont,'SF Pro Text',system-ui,'Segoe UI',Roboto,sans-serif;--font-mono:'PT Mono',ui-monospace,'SF Mono',Menlo,monospace;
font:14px/1.5 var(--font-ui);-webkit-font-smoothing:antialiased}
@media (prefers-color-scheme:dark){:root{color-scheme:dark;--paper:#0f1012;--ink:#e4e2dc;--ink-2:#b3b1ab;--ink-3:#8d8f95;--rule-strong:#5e6066;--act:#8c98ff;--act-ink:#0f1012;--act-ring:rgba(140,152,255,.6);--bad:#f07a6a}}
*{box-sizing:border-box}
body{display:grid;place-items:center;min-height:100vh;margin:0;padding:16px;background:var(--paper);color:var(--ink);caret-color:var(--act)}
form{display:grid;gap:8px;width:min(360px,100%)}
h1{margin:0 0 12px;font:400 15px var(--font-mono);letter-spacing:.02em}
label{font:11.5px var(--font-mono);letter-spacing:.06em;text-transform:uppercase;color:var(--ink-3)}
input,button{font:inherit;height:36px;border-radius:2px}
input{padding:0 10px;border:1px solid var(--rule-strong);background:var(--paper);color:var(--ink)}
input:focus{outline:2px solid var(--act-ring);outline-offset:1px;border-color:var(--act)}
.primary{margin-top:4px;border:1px solid var(--act);background:var(--act);color:var(--act-ink);font-family:var(--font-mono);font-size:13px;cursor:pointer}
.primary:hover{border-color:var(--ink)}
.primary:focus-visible{outline:2px solid var(--act-ring);outline-offset:2px}
.err{margin:0;color:var(--bad);font-size:13px}
.note{margin:8px 0 0;color:var(--ink-2);font-size:13px}
</style></head><body>
<form method="post" action="/login">
<h1>DSX</h1>
<label for="token">Access token</label>
<input id="token" name="token" type="password" autocomplete="current-password" autofocus required>
<input type="hidden" name="next" value="{{.Next}}">
{{if .Failed}}<p class="err" role="alert">Wrong token</p>{{end}}
<button type="submit" class="primary">Sign in</button>
<p class="note">The token is printed at startup and stored in the data folder.</p>
</form></body></html>`))

var lookAgainTemplate = template.Must(template.New("again").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta http-equiv="refresh" content="0;url={{.}}"><title>DSX</title></head>
<body><a href="{{.}}">Continue</a></body></html>`))

func lookAgain(w http.ResponseWriter, next string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = lookAgainTemplate.Execute(w, next)
}

func loginPage(w http.ResponseWriter, next string, failed bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_ = loginTemplate.Execute(w, struct {
		Next   string
		Failed bool
	}{next, failed})
}

func (a *auth) authorized(r *http.Request) bool {
	if c, err := r.Cookie(CookieName); err == nil && a.valid(c.Value) {
		return true
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && a.valid(bearer)
}

func (a *auth) valid(token string) bool {
	return subtle.ConstantTimeCompare([]byte(token), a.token) == 1
}

// spaHandler serves files from static and falls back to index.html for
// client-side routes. Paths with an extension are assets and 404 when missing.
func spaHandler(static fs.FS) http.Handler {
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(static, name); errors.Is(err, fs.ErrNotExist) {
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, static, "index.html")
			return
		}
		if name == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	// Status and headers are already written; encode errors typically mean a closed connection.
	_ = json.NewEncoder(w).Encode(v)
}
