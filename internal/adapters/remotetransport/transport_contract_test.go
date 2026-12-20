package remotetransport_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/remotetransport"
	"github.com/igorzygin/go-chamber/internal/adapters/rtcsignal"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/pion/webrtc/v4"
)

const contractToken = "contract-secret-token"

type memRTCSettings struct {
	mu       sync.Mutex
	settings domain.RTCSettings
}

func (m *memRTCSettings) LoadRTCSettings(context.Context) (domain.RTCSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings, nil
}
func (m *memRTCSettings) SaveRTCSettings(_ context.Context, s domain.RTCSettings) error {
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	return nil
}

type fakeFolders map[string][]app.FolderEntry

func (f fakeFolders) ReadFolder(dir string) ([]app.FolderEntry, error) { return f[dir], nil }

type fakeCompleter struct{}

func (fakeCompleter) Files(context.Context, domain.SessionID, string) ([]app.FileMatch, error) {
	return []app.FileMatch{{Path: "main.go"}}, nil
}
func (fakeCompleter) Commands(context.Context, domain.SessionID) ([]app.Command, error) {
	return []app.Command{{Name: "compact", Description: "compact context"}}, nil
}

type fakeSessions struct {
	mu       sync.Mutex
	sessions map[domain.SessionID]domain.SessionSnapshot
	events   *hub.Hub
	sent     []string
	steered  []string
	answered []app.RequestAnswer
	requests []domain.Request
}

func newFakeSessions(events *hub.Hub) *fakeSessions {
	return &fakeSessions{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentClaude, Cwd: "/home/u/proj", Title: "Demo", Status: domain.StatusIdle},
		},
		events:   events,
		requests: []domain.Request{{ID: "r1", SessionID: "s1", Kind: domain.RequestPermission, State: domain.RequestPending, Title: "Bash"}},
	}
}

func (f *fakeSessions) CreateSession(_ context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := domain.SessionSnapshot{ID: "s2", Agent: agent, Cwd: cwd, Status: domain.StatusIdle}
	f.sessions[s.ID] = s
	return s, nil
}
func (f *fakeSessions) ListSessions(context.Context) ([]domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(f.sessions))
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeSessions) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}
func (f *fakeSessions) SendMessage(_ context.Context, id domain.SessionID, text string) error {
	f.mu.Lock()
	f.sent = append(f.sent, text)
	f.mu.Unlock()
	f.events.Publish(domain.Event{SessionID: id, Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "a1", Text: "echo:" + text}})
	return nil
}
func (f *fakeSessions) SendInput(context.Context, domain.SessionID, string, []app.Image) error {
	return nil
}
func (f *fakeSessions) Steer(_ context.Context, _ domain.SessionID, text string) error {
	f.mu.Lock()
	f.steered = append(f.steered, text)
	f.mu.Unlock()
	return nil
}
func (f *fakeSessions) Interrupt(context.Context, domain.SessionID) error { return nil }
func (f *fakeSessions) Continue(context.Context, domain.SessionID) error  { return nil }
func (f *fakeSessions) SetAutoContinue(_ context.Context, id domain.SessionID, on bool) (domain.SessionSnapshot, error) {
	return f.GetSession(context.Background(), id)
}
func (f *fakeSessions) Fork(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	return f.CreateSession(context.Background(), domain.AgentClaude, "/home/u/proj")
}
func (f *fakeSessions) ForkTo(_ context.Context, id domain.SessionID, _ domain.AgentKind) (domain.SessionSnapshot, error) {
	return f.Fork(context.Background(), id)
}
func (f *fakeSessions) StopTask(context.Context, domain.SessionID, string) error { return nil }
func (f *fakeSessions) SetApprovalReviewer(_ context.Context, id domain.SessionID, _ domain.ApprovalReviewer) (domain.SessionSnapshot, error) {
	return f.GetSession(context.Background(), id)
}
func (f *fakeSessions) RespondRequest(_ context.Context, _ domain.SessionID, _ domain.RequestID, answer app.RequestAnswer) error {
	f.mu.Lock()
	f.answered = append(f.answered, answer)
	f.mu.Unlock()
	return nil
}
func (f *fakeSessions) PendingRequests(context.Context) []domain.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Request(nil), f.requests...)
}
func (f *fakeSessions) Account(context.Context, domain.AgentKind) (app.AccountInfo, error) {
	return app.AccountInfo{}, nil
}
func (f *fakeSessions) StartLogin(context.Context, domain.AgentKind) (app.LoginChallenge, error) {
	return app.LoginChallenge{}, nil
}
func (f *fakeSessions) Quotas(context.Context) ([]domain.QuotaSnapshot, error) {
	return []domain.QuotaSnapshot{{Agent: domain.AgentClaude}}, nil
}
func (f *fakeSessions) RefreshQuota(context.Context, domain.AgentKind) (domain.QuotaSnapshot, error) {
	return domain.QuotaSnapshot{Agent: domain.AgentClaude}, nil
}
func (f *fakeSessions) SetModel(_ context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.Model, s.Effort = model, effort
	f.sessions[id] = s
	return s, nil
}
func (f *fakeSessions) SetPermissionMode(_ context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.PermissionMode = mode
	f.sessions[id] = s
	return s, nil
}
func (f *fakeSessions) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	return []app.ModelInfo{{ID: "claude-opus-4", Name: "Opus 4"}}, nil
}

type testServerEnv struct {
	ts        *httptest.Server
	relayTS   *httptest.Server
	events    *hub.Hub
	sessions  *fakeSessions
	rtcCfg    *memRTCSettings
	remoteRTC *httpapi.RemoteRTCGroup
	cancel    context.CancelFunc
}

func newContractEnv(t *testing.T, rtcEnabled bool) *testServerEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	events := hub.New()
	sessions := newFakeSessions(events)
	rtcCfg := &memRTCSettings{settings: domain.RTCSettings{Enabled: rtcEnabled}}
	remoteRTC := httpapi.NewRemoteRTCGroup(httpapi.RemoteRTCConfig{
		Version:     "contract-v1",
		Events:      events,
		Presence:    app.NewPresence(),
		RTCSettings: rtcCfg,
		Lifecycle:   ctx,
	})
	handler := httpapi.NewServerWithGroups(
		httpapi.AuthConfig{Token: contractToken},
		httpapi.NewSessionsGroup(httpapi.SessionsConfig{
			Sessions: sessions,
			Events:   events,
			Complete: fakeCompleter{},
		}),
		httpapi.NewWorkspaceGroup(httpapi.WorkspaceConfig{
			Folders: app.NewFolders(app.FoldersConfig{
				Home:   "/home/u",
				Reader: fakeFolders{"/home/u": {{Name: "proj", Repo: true}}},
			}),
		}),
		httpapi.NewTerminalsGroup(httpapi.TerminalsConfig{
			RTCSettings: rtcCfg,
			Lifecycle:   ctx,
		}),
		httpapi.NewSystemGroup(httpapi.SystemConfig{
			Version:  "contract-v1",
			Events:   events,
			Sessions: sessions,
			Presence: app.NewPresence(),
		}),
		remoteRTC,
	)
	ts := httptest.NewServer(handler)
	relay := rtcsignal.NewRelay(rtcsignal.RelayConfig{OfferTimeout: 5 * time.Second})
	relayTS := httptest.NewServer(relay.Handler())

	hostClient, err := rtcsignal.NewHostClient(rtcsignal.HostConfig{
		BaseURL: relayTS.URL,
		Secret:  contractToken,
		Answer: func(ctx context.Context, offer rtcsignal.SDPMessage) (rtcsignal.SDPMessage, error) {
			ans, err := remoteRTC.HandleOffer(ctx, webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP})
			if err != nil {
				return rtcsignal.SDPMessage{}, err
			}
			return rtcsignal.SDPMessage{Type: "answer", SDP: ans.SDP}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go hostClient.Run(ctx)

	env := &testServerEnv{
		ts:        ts,
		relayTS:   relayTS,
		events:    events,
		sessions:  sessions,
		rtcCfg:    rtcCfg,
		remoteRTC: remoteRTC,
		cancel:    cancel,
	}
	t.Cleanup(func() {
		cancel()
		ts.Close()
		relayTS.Close()
	})
	return env
}

func runBackendContract(t *testing.T, backend remoteclient.Backend, wantActive string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := backend.Health(ctx); err != nil {
		t.Fatalf("Health: %v", err)
	}
	folders, err := backend.ListFolders(ctx, "", false)
	if err != nil || len(folders.Folders) != 1 || folders.Folders[0].Name != "proj" {
		t.Fatalf("ListFolders = %+v %v", folders, err)
	}
	sessions, err := backend.ListSessions(ctx)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("ListSessions = %+v %v", sessions, err)
	}
	got, err := backend.GetSession(ctx, "s1")
	if err != nil || got.Title != "Demo" {
		t.Fatalf("GetSession = %+v %v", got, err)
	}
	created, err := backend.CreateSession(ctx, remoteclient.CreateSessionParams{
		Agent: domain.AgentClaude, Cwd: "/home/u/proj", Model: "claude-opus-4", PermissionMode: "plan",
	})
	if err != nil || created.ID != "s2" || created.Model != "claude-opus-4" {
		t.Fatalf("CreateSession = %+v %v", created, err)
	}
	backend.SetSubscribedSession("s1")
	if err := backend.SendMessage(ctx, "s1", "hi-transport"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := backend.Steer(ctx, "s1", "steer-it"); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if err := backend.Interrupt(ctx, "s1"); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	if err := backend.Continue(ctx, "s1"); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	if _, err := backend.Fork(ctx, "s1"); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if s, err := backend.SetModel(ctx, "s1", "claude-sonnet", "high"); err != nil || s.Model != "claude-sonnet" {
		t.Fatalf("SetModel = %+v %v", s, err)
	}
	if s, err := backend.SetPermissionMode(ctx, "s1", "acceptEdits"); err != nil || s.PermissionMode != "acceptEdits" {
		t.Fatalf("SetPermissionMode = %+v %v", s, err)
	}
	if models, err := backend.ListModels(ctx, domain.AgentClaude, "/home/u/proj"); err != nil || len(models) != 1 {
		t.Fatalf("ListModels = %+v %v", models, err)
	}
	if reqs, err := backend.PendingRequests(ctx); err != nil || len(reqs) != 1 {
		t.Fatalf("PendingRequests = %+v %v", reqs, err)
	}
	if err := backend.RespondRequest(ctx, "s1", "r1", app.RequestAnswer{Allow: true}); err != nil {
		t.Fatalf("RespondRequest: %v", err)
	}
	if files, err := backend.CompleteFiles(ctx, "s1", "main"); err != nil || len(files) != 1 {
		t.Fatalf("CompleteFiles = %+v %v", files, err)
	}
	if cmds, err := backend.ListCommands(ctx, "s1"); err != nil || len(cmds) != 1 {
		t.Fatalf("ListCommands = %+v %v", cmds, err)
	}
	if quotas, err := backend.ListQuotas(ctx); err != nil || len(quotas) != 1 {
		t.Fatalf("ListQuotas = %+v %v", quotas, err)
	}
	if evs, err := backend.SessionEventsSince(ctx, "s1", 0); err != nil || len(evs) == 0 {
		t.Fatalf("SessionEventsSince = %d %v", len(evs), err)
	}

	// Verify live event delivery from SendMessage.
	deadline := time.After(5 * time.Second)
	for {
		select {
		case se := <-backend.Events():
			if se.Event != nil && se.Event.Delta != nil && se.Event.Delta.Text == "echo:hi-transport" {
				if st := backend.Status(); st.Active != wantActive {
					t.Fatalf("Status.Active = %q, want %q", st.Active, wantActive)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for live streamed event")
		}
	}
}

func TestTransportContractAllModes(t *testing.T) {
	env := newContractEnv(t, true)
	dialer := remotetransport.Dialer{Opts: remotetransport.DialerOptions{
		HTTPClient:      env.ts.Client(),
		IncludeLoopback: true,
	}}

	t.Run("HTTP+WS", func(t *testing.T) {
		b, err := dialer.Connect(context.Background(), remoteclient.ServerProfile{
			Name: "http", URL: env.ts.URL, Transport: remoteclient.TransportHTTP,
		}, contractToken)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = b.Close() }()
		// Wait briefly for WS to connect.
		time.Sleep(100 * time.Millisecond)
		runBackendContract(t, b, "http")
	})

	t.Run("WebRTC-Direct", func(t *testing.T) {
		b, err := dialer.Connect(context.Background(), remoteclient.ServerProfile{
			Name: "rtc-direct", URL: env.ts.URL, Transport: remoteclient.TransportWebRTC, Signaling: remoteclient.SignalingDirect,
		}, contractToken)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = b.Close() }()
		runBackendContract(t, b, "webrtc")
	})

	t.Run("WebRTC-ZeroTrust-Rendezvous-NoHTTPURL", func(t *testing.T) {
		// Retry briefly until the host WS registers with the relay.
		var b remoteclient.Backend
		var err error
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			b, err = dialer.Connect(context.Background(), remoteclient.ServerProfile{
				Name:         "rtc-nat",
				SignalingURL: env.relayTS.URL, // Note: NO server URL at all!
				Transport:    remoteclient.TransportWebRTC,
				Signaling:    remoteclient.SignalingRendezvous,
			}, contractToken)
			if err == nil {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("rendezvous connect failed: %v", err)
		}
		defer func() { _ = b.Close() }()
		if st := b.Status(); st.SignalingUsed != "rendezvous" {
			t.Fatalf("SignalingUsed = %q, want rendezvous", st.SignalingUsed)
		}
		runBackendContract(t, b, "webrtc")
	})
}

func TestAdaptiveFallbackAndLiveSwitch(t *testing.T) {
	// Server has WebRTC disabled -> auto mode seamlessly falls back to HTTP+WS.
	env := newContractEnv(t, false)
	dialer := remotetransport.Dialer{Opts: remotetransport.DialerOptions{
		HTTPClient:      env.ts.Client(),
		IncludeLoopback: true,
	}}
	b, err := dialer.Connect(context.Background(), remoteclient.ServerProfile{
		Name:          "auto",
		URL:           env.ts.URL,
		Transport:     remoteclient.TransportAuto,
		WebRTCTimeout: 2 * time.Second,
	}, contractToken)
	if err != nil {
		t.Fatalf("auto connect with RTC disabled failed: %v", err)
	}
	defer func() { _ = b.Close() }()
	if st := b.Status(); st.Active != "http" {
		t.Fatalf("expected http fallback, got %+v", st)
	}
	if err := b.Health(context.Background()); err != nil {
		t.Fatalf("Health over fallback: %v", err)
	}

	// Re-enable WebRTC on server and live-switch to WebRTC!
	_ = env.rtcCfg.SaveRTCSettings(context.Background(), domain.RTCSettings{Enabled: true})
	if err := b.SetTransportMode(context.Background(), remoteclient.TransportWebRTC); err != nil {
		t.Fatalf("SetTransportMode(webrtc): %v", err)
	}
	if st := b.Status(); st.Active != "webrtc" {
		t.Fatalf("after live switch: %+v", st)
	}
	if err := b.Reconnect(context.Background()); err != nil {
		t.Fatalf("Reconnect: %v", err)
	}

	// Non-2xx error handling & pagination call.
	if _, err := b.GetSession(context.Background(), "nonexistent"); err == nil {
		t.Fatal("expected 404 error for nonexistent session")
	}
	if _, err := b.SessionEventsPage(context.Background(), "s1", 10, 20); err != nil {
		t.Fatalf("SessionEventsPage: %v", err)
	}

	// Drain queued events from earlier switches before testing drop auto-reconnect.
	for {
		select {
		case <-b.Events():
		default:
			goto drained
		}
	}
drained:
	// Simulate server-side WebRTC drop and verify automatic reconnect + ResyncRequired.
	env.remoteRTC.CancelPeers()
	resynced := false
	deadline := time.After(6 * time.Second)
	for !resynced {
		select {
		case se := <-b.Events():
			if se.ResyncRequired {
				resynced = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for auto-reconnect ResyncRequired after WebRTC drop")
		}
	}
	if err := b.Health(context.Background()); err != nil {
		t.Fatalf("Health after auto-reconnect: %v", err)
	}

	// Invalid transport mode rejected.
	if err := b.SetTransportMode(context.Background(), "invalid"); err == nil {
		t.Fatal("expected error for invalid transport mode")
	}
}

func TestSignalingAutoFallsBackToRendezvousWhenHTTPUnreachable(t *testing.T) {
	env := newContractEnv(t, true)
	dialer := remotetransport.Dialer{Opts: remotetransport.DialerOptions{
		HTTPClient:      env.ts.Client(),
		IncludeLoopback: true,
	}}

	// Invalid profile rejected.
	if _, err := dialer.Connect(context.Background(), remoteclient.ServerProfile{}, contractToken); err == nil {
		t.Fatal("expected validation error for empty profile")
	}

	// Point URL at a closed port (simulating dead homechamber HTTPS tunnel),
	// while Rendezvous relay is reachable -> SignalingAuto falls back seamlessly!
	dead := httptest.NewServer(nil)
	deadURL := dead.URL
	dead.Close()

	var b remoteclient.Backend
	var err error
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		b, err = dialer.Connect(context.Background(), remoteclient.ServerProfile{
			Name:          "flaky-home",
			URL:           deadURL,
			SignalingURL:  env.relayTS.URL,
			Transport:     remoteclient.TransportWebRTC,
			Signaling:     remoteclient.SignalingAuto,
			WebRTCTimeout: 3 * time.Second,
		}, contractToken)
		if err == nil {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("SignalingAuto fallback to rendezvous failed: %v", err)
	}
	defer func() { _ = b.Close() }()
	if st := b.Status(); st.Active != "webrtc" || st.SignalingUsed != "rendezvous" {
		t.Fatalf("status = %+v, want webrtc via rendezvous", st)
	}
	if err := b.Health(context.Background()); err != nil {
		t.Fatalf("Health after rendezvous fallback: %v", err)
	}
}
