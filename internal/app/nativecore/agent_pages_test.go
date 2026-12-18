package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type memAgentPageRepo struct {
	mu    sync.Mutex
	pages map[string]domain.AgentPage
	order []string
}

func newMemAgentPageRepo() *memAgentPageRepo {
	return &memAgentPageRepo{pages: map[string]domain.AgentPage{}}
}

func (m *memAgentPageRepo) SaveAgentPage(_ context.Context, page domain.AgentPage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pages[page.ID] = page
	m.order = append(m.order, page.ID)
	return nil
}

func (m *memAgentPageRepo) GetAgentPage(_ context.Context, id string) (domain.AgentPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pages[id]
	if !ok {
		return domain.AgentPage{}, ErrAgentPageNotFound
	}
	return p, nil
}

func (m *memAgentPageRepo) ListAgentPages(_ context.Context, sessionID domain.SessionID) ([]domain.AgentPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.AgentPage
	for _, id := range m.order {
		if p := m.pages[id]; p.SessionID == sessionID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memAgentPageRepo) UpdateAgentPage(_ context.Context, page domain.AgentPage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.pages[page.ID]; !ok {
		return ErrAgentPageNotFound
	}
	m.pages[page.ID] = page
	return nil
}

type runtimePageResponder struct {
	rt *NativeRuntime
}

func (r runtimePageResponder) RespondRequest(ctx context.Context, _ domain.SessionID, reqID domain.RequestID, ans app.RequestAnswer) error {
	return r.rt.Respond(ctx, reqID, ans)
}

func TestRenderPageToolDisplayOnlyAndInteractiveWait(t *testing.T) {
	ctx := t.Context()
	sessions := newMemRepo()
	s, _ := domain.NewSession("s1", domain.AgentNative, t.TempDir())
	_ = sessions.Save(ctx, s.Snapshot())
	repo := newMemAgentPageRepo()

	var rt *NativeRuntime
	pages := NewAgentPages(repo, sessions, nil)
	rt = NewNativeRuntime(NativeRuntimeConfig{
		SessionID:  "s1",
		Tools:      &nativeTestTools{name: "read"},
		AgentPages: pages,
	})
	t.Cleanup(func() { _ = rt.Close() })
	pages.responder = runtimePageResponder{rt: rt}

	// Verify render_page is exposed in definitions
	foundDef := false
	for _, d := range rt.definitions() {
		if d.Name == renderPageTool.Name {
			foundDef = true
		}
	}
	if !foundDef {
		t.Fatal("render_page missing from NativeRuntime definitions")
	}

	// 1. Display-only page returns immediately
	out, err := rt.execute(ctx, "t1", domain.ModelToolCall{
		Name:      "render_page",
		Arguments: json.RawMessage(`{"title":"Status Chart","kind":"html","body":"<div>OK</div>","wait_for_response":false}`),
	}, false)
	if err != nil || !strings.Contains(out, `"status":"open"`) {
		t.Fatalf("display-only render_page = (%q, %v)", out, err)
	}

	// 2. Interactive page waits on RequestPage and resolves when AgentPages.Respond submits
	done := make(chan struct {
		out string
		err error
	}, 1)
	go func() {
		o, e := rt.execute(ctx, "t2", domain.ModelToolCall{
			Name:      "render_page",
			Arguments: json.RawMessage(`{"title":"Pick Variant","kind":"form","body":"<form><input name='v'/></form>","wait_for_response":true}`),
		}, false)
		done <- struct {
			out string
			err error
		}{o, e}
	}()

	var openedReq *domain.Request
	deadline := time.After(2 * time.Second)
	for openedReq == nil {
		select {
		case ev := <-rt.Events():
			if ev.Type == domain.EventRequestOpened && ev.Request != nil && ev.Request.Kind == domain.RequestPage {
				openedReq = ev.Request
			}
		case <-deadline:
			t.Fatal("timed out waiting for RequestPage event")
		}
	}
	var payload struct {
		PageID string `json:"pageId"`
	}
	_ = json.Unmarshal(openedReq.Payload, &payload)
	if payload.PageID == "" {
		t.Fatalf("missing pageId in request payload: %s", string(openedReq.Payload))
	}

	updated, err := pages.Respond(ctx, "s1", payload.PageID, "submit", json.RawMessage(`{"variant":"B"}`))
	if err != nil || updated.Status != domain.AgentPageSubmitted {
		t.Fatalf("Respond submit = (%+v, %v)", updated, err)
	}
	res := <-done
	if res.err != nil || !strings.Contains(res.out, `"variant":"B"`) {
		t.Fatalf("interactive render_page result = (%q, %v)", res.out, res.err)
	}

	// 3. Dismissing a second interactive page returns dismissed status
	go func() {
		o, e := rt.execute(ctx, "t3", domain.ModelToolCall{
			Name:      "render_page",
			Arguments: json.RawMessage(`{"title":"Optional","kind":"html","body":"<p>x</p>","wait_for_response":true}`),
		}, false)
		done <- struct {
			out string
			err error
		}{o, e}
	}()
	openedReq = nil
	deadline = time.After(2 * time.Second)
	for openedReq == nil {
		select {
		case ev := <-rt.Events():
			if ev.Type == domain.EventRequestOpened && ev.Request != nil && ev.Request.Kind == domain.RequestPage {
				openedReq = ev.Request
			}
		case <-deadline:
			t.Fatal("timed out waiting for second RequestPage event")
		}
	}
	_ = json.Unmarshal(openedReq.Payload, &payload)
	if _, err := pages.Respond(ctx, "s1", payload.PageID, "dismiss", nil); err != nil {
		t.Fatalf("Respond dismiss: %v", err)
	}
	res = <-done
	if res.err != nil || !strings.Contains(res.out, `"status":"dismissed"`) {
		t.Fatalf("dismissed render_page result = (%q, %v)", res.out, res.err)
	}

	// 4. List returns all 3 pages and error checks work
	list, err := pages.List(ctx, "s1")
	if err != nil || len(list) != 3 {
		t.Fatalf("List = (%d, %v)", len(list), err)
	}
	if _, err := pages.Respond(ctx, "s1", "missing", "submit", nil); !errors.Is(err, ErrAgentPageNotFound) {
		t.Fatalf("missing page err = %v", err)
	}
	if _, err := pages.Respond(ctx, "s1", payload.PageID, "bad", nil); !errors.Is(err, domain.ErrInvalidAgentPage) {
		t.Fatalf("invalid action err = %v", err)
	}
}
