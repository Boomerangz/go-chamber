package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeRunnerSessions struct {
	mu       sync.Mutex
	snap     domain.SessionSnapshot
	reqs     []domain.Request
	events   *hub.Hub
	answered []app.RequestAnswer
	onSend   func()
}

func (f *fakeRunnerSessions) CreateSession(_ context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap = domain.SessionSnapshot{ID: "s1", Agent: agent, Cwd: cwd, Status: domain.StatusIdle}
	return f.snap, nil
}
func (f *fakeRunnerSessions) GetSession(context.Context, domain.SessionID) (domain.SessionSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, nil
}
func (f *fakeRunnerSessions) SendMessage(context.Context, domain.SessionID, string) error {
	f.mu.Lock()
	f.snap.Status = domain.StatusRunning
	fn := f.onSend
	f.mu.Unlock()
	if fn != nil {
		go fn()
	}
	return nil
}
func (f *fakeRunnerSessions) Interrupt(context.Context, domain.SessionID) error {
	f.mu.Lock()
	f.snap.Status = domain.StatusInterrupted
	f.mu.Unlock()
	return nil
}
func (f *fakeRunnerSessions) RespondRequest(_ context.Context, _ domain.SessionID, _ domain.RequestID, ans app.RequestAnswer) error {
	f.mu.Lock()
	f.answered = append(f.answered, ans)
	f.reqs = nil
	f.snap.Status = domain.StatusIdle
	f.mu.Unlock()
	f.events.Publish(domain.Event{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "denied ok"}})
	f.events.Publish(domain.Event{Seq: 4, SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "denied ok"}})
	return nil
}
func (f *fakeRunnerSessions) PendingRequests(context.Context) []domain.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Request(nil), f.reqs...)
}
func (f *fakeRunnerSessions) SetModel(_ context.Context, _ domain.SessionID, _, _ string) (domain.SessionSnapshot, error) {
	return f.snap, nil
}
func (f *fakeRunnerSessions) SetPermissionMode(_ context.Context, _ domain.SessionID, _ string) (domain.SessionSnapshot, error) {
	return f.snap, nil
}

func TestHeadlessRunnerTextJSONStreamAndRequestPolicies(t *testing.T) {
	t.Run("json_success", func(t *testing.T) {
		events := hub.New()
		sess := &fakeRunnerSessions{events: events}
		sess.onSend = func() {
			time.Sleep(10 * time.Millisecond)
			sess.mu.Lock()
			sess.snap.Status = domain.StatusIdle
			sess.mu.Unlock()
			events.Publish(domain.Event{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "hello"}})
			events.Publish(domain.Event{Seq: 2, SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "hello"}})
		}
		var out, errOut bytes.Buffer
		code := Run(context.Background(), sess, events, Options{
			Agent:  domain.AgentNative,
			Cwd:    "/tmp",
			Prompt: "hi",
			Output: "json",
		}, &out, &errOut)
		if code != ExitOK {
			t.Fatalf("code=%d stderr=%s", code, errOut.String())
		}
		var res JSONResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil || res.Final != "hello" || res.SessionID != "s1" {
			t.Fatalf("unexpected json: %s err=%v", out.String(), err)
		}
	})

	t.Run("request_policy_fail_and_deny", func(t *testing.T) {
		events := hub.New()
		sess := &fakeRunnerSessions{events: events}
		sess.onSend = func() {
			time.Sleep(10 * time.Millisecond)
			req := domain.Request{ID: "r1", SessionID: "s1", Kind: domain.RequestPermission, Title: "bash"}
			sess.mu.Lock()
			sess.reqs = []domain.Request{req}
			sess.mu.Unlock()
			events.Publish(domain.Event{Seq: 1, SessionID: "s1", Type: domain.EventRequestOpened, Request: &req})
		}
		var out, errOut bytes.Buffer
		code := Run(context.Background(), sess, events, Options{
			Agent:         domain.AgentNative,
			Cwd:           "/tmp",
			Prompt:        "hi",
			Output:        "json",
			RequestPolicy: "fail",
		}, &out, &errOut)
		if code != ExitNeedsAnswer {
			t.Fatalf("expected ExitNeedsAnswer (4), got %d: %s", code, out.String())
		}

		// Now with deny policy.
		events2 := hub.New()
		sess2 := &fakeRunnerSessions{events: events2}
		sess2.onSend = func() {
			time.Sleep(10 * time.Millisecond)
			req := domain.Request{ID: "r1", SessionID: "s1", Kind: domain.RequestPermission, Title: "bash"}
			sess2.mu.Lock()
			sess2.reqs = []domain.Request{req}
			sess2.mu.Unlock()
			events2.Publish(domain.Event{Seq: 1, SessionID: "s1", Type: domain.EventRequestOpened, Request: &req})
		}
		out.Reset()
		errOut.Reset()
		code2 := Run(context.Background(), sess2, events2, Options{
			Agent:         domain.AgentNative,
			Cwd:           "/tmp",
			Prompt:        "hi",
			Output:        "text",
			RequestPolicy: "deny",
		}, &out, &errOut)
		if code2 != ExitOK || !strings.Contains(out.String(), "denied ok") {
			t.Fatalf("expected deny policy to finish with code 0, got %d out=%q err=%q", code2, out.String(), errOut.String())
		}
	})
}


func TestRunOutputsResumeErrorsAndTimeout(t *testing.T) {
	t.Run("invalid options", func(t *testing.T) {
		bus := hub.New()
		s := &fakeRunnerSessions{}
		var out, errOut strings.Builder
		if code := Run(context.Background(), s, bus, Options{Prompt: "", Agent: domain.AgentNative}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("empty prompt = %d, want 2", code)
		}
		if code := Run(context.Background(), s, bus, Options{Prompt: "hi", Agent: domain.AgentNative, Output: "xml"}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("bad output = %d, want 2", code)
		}
		if code := Run(context.Background(), s, bus, Options{Prompt: "hi", Agent: domain.AgentNative, RequestPolicy: "allow"}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("bad policy = %d, want 2", code)
		}
		if code := Run(context.Background(), s, bus, Options{Prompt: "hi"}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("missing agent = %d, want 2", code)
		}
	})

	t.Run("json output and resume with mismatch", func(t *testing.T) {
		bus := hub.New()
		var s *fakeRunnerSessions
		s = &fakeRunnerSessions{
			events: bus,
			snap:   domain.SessionSnapshot{ID: "s-res", Agent: domain.AgentNative, Cwd: "/tmp", Status: domain.StatusIdle},
			onSend: func() {
				time.Sleep(10 * time.Millisecond)
				s.mu.Lock()
				s.snap.Status = domain.StatusIdle
				s.mu.Unlock()
				bus.Publish(domain.Event{SessionID: "s-res", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "json-ok"}})
				bus.Publish(domain.Event{SessionID: "s-res", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "json-ok"}})
			},
		}
		var out, errOut strings.Builder
		if code := Run(context.Background(), s, bus, Options{SessionID: "s-res", Agent: domain.AgentClaude, Prompt: "hi"}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("agent mismatch = %d, want 2", code)
		}
		if code := Run(context.Background(), s, bus, Options{SessionID: "s-res", Cwd: "/var", Prompt: "hi"}, &out, &errOut); code != ExitInvalidArgs {
			t.Fatalf("cwd mismatch = %d, want 2", code)
		}
		out.Reset()
		errOut.Reset()
		code := Run(context.Background(), s, bus, Options{
			SessionID: "s-res",
			Prompt:    "hi",
			Output:    "json",
			Model:     "gpt-5",
		}, &out, &errOut)
		if code != ExitOK || !strings.Contains(out.String(), `"json-ok"`) {
			t.Fatalf("json output code=%d out=%q err=%q", code, out.String(), errOut.String())
		}
	})

	t.Run("stream output, error, stopped, timeout", func(t *testing.T) {
		bus := hub.New()
		mode := ""
		var s *fakeRunnerSessions
		s = &fakeRunnerSessions{
			events: bus,
			onSend: func() {
				time.Sleep(10 * time.Millisecond)
				switch mode {
				case "err":
					s.mu.Lock()
					s.snap.Status = domain.StatusIdle
					s.mu.Unlock()
					bus.Publish(domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{IsError: true, Text: "failed"}})
				case "stop":
					s.mu.Lock()
					s.snap.Status = domain.StatusInterrupted
					s.mu.Unlock()
					bus.Publish(domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Stopped: true}})
				case "hang":
					// wait for timeout
				default:
					s.mu.Lock()
					s.snap.Status = domain.StatusIdle
					s.mu.Unlock()
					bus.Publish(domain.Event{SessionID: "s1", Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "a1", Text: "part"}})
					bus.Publish(domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "part"}})
				}
			},
		}
		var out, errOut strings.Builder
		if code := Run(context.Background(), s, bus, Options{Agent: domain.AgentNative, Cwd: "/tmp", Prompt: "ok", Output: "stream"}, &out, &errOut); code != ExitOK || !strings.Contains(out.String(), `"turn.ended"`) {
			t.Fatalf("stream code=%d out=%q", code, out.String())
		}
		out.Reset()
		mode = "err"
		if code := Run(context.Background(), s, bus, Options{Agent: domain.AgentNative, Cwd: "/tmp", Prompt: "err", Output: "text"}, &out, &errOut); code != ExitError {
			t.Fatalf("IsError code=%d, want 1", code)
		}
		out.Reset()
		mode = "stop"
		if code := Run(context.Background(), s, bus, Options{Agent: domain.AgentNative, Cwd: "/tmp", Prompt: "stop", Output: "text"}, &out, &errOut); code != ExitCancelled {
			t.Fatalf("Stopped code=%d, want 6", code)
		}
		out.Reset()
		mode = "hang"
		if code := Run(context.Background(), s, bus, Options{Agent: domain.AgentNative, Cwd: "/tmp", Prompt: "hang", Output: "text", Timeout: 40 * time.Millisecond}, &out, &errOut); code != ExitTimeout {
			t.Fatalf("Timeout code=%d, want 5", code)
		}
	})
}
