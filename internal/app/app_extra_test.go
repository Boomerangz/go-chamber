package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type funcFactory struct {
	mu    sync.Mutex
	start func(context.Context, StartRequest) (AgentRuntime, error)
}

func (f *funcFactory) Start(ctx context.Context, req StartRequest) (AgentRuntime, error) {
	f.mu.Lock()
	fn := f.start
	f.mu.Unlock()
	return fn(ctx, req)
}

type pidRuntime struct {
	*fakeRuntime
	pid int32
}

func (r *pidRuntime) PID() int32 { return r.pid }

type autoReviewFakeRuntime struct {
	*fakeRuntime
	onAutoReview func(turn domain.TurnID, prompt string, done chan<- domain.TurnResult) error
	onHandoff    func(turn domain.TurnID, prompt string, done chan<- domain.TurnResult) error
}

func (r *autoReviewFakeRuntime) SendAutoReview(_ context.Context, turn domain.TurnID, prompt string, _ bool, done chan<- domain.TurnResult) error {
	if r.onAutoReview != nil {
		return r.onAutoReview(turn, prompt, done)
	}
	return nil
}

func (r *autoReviewFakeRuntime) SendReviewHandoff(_ context.Context, turn domain.TurnID, prompt string, done chan<- domain.TurnResult) error {
	if r.onHandoff != nil {
		return r.onHandoff(turn, prompt, done)
	}
	return nil
}

func TestManagerProcessSessions(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	bus := newFakeBus()
	var pidSeq int32 = 4200
	factory := &funcFactory{
		start: func(_ context.Context, _ StartRequest) (AgentRuntime, error) {
			rt := newFakeRuntime("native-1")
			pid := pidSeq
			switch pidSeq {
			case 4200:
				pidSeq = 4201
			case 4201:
				pid = 4200
				pidSeq = 0
			}
			return &pidRuntime{fakeRuntime: rt, pid: pid}, nil
		},
	}
	m := NewManager(ManagerConfig{Repo: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)

	s1, err := m.CreateSession(ctx, domain.AgentClaude, "/tmp/p1")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := m.CreateSession(ctx, domain.AgentClaude, "/tmp/p2")
	if err != nil {
		t.Fatal(err)
	}
	s3, err := m.CreateSession(ctx, domain.AgentClaude, "/tmp/p3")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{s1.ID, s2.ID, s3.ID} {
		if err := m.SendMessage(ctx, id, "hi"); err != nil {
			t.Fatal(err)
		}
	}
	procs := m.ProcessSessions()
	if len(procs) != 1 || len(procs[4200]) != 2 {
		t.Fatalf("ProcessSessions = %+v", procs)
	}
	if procs[4200][0] > procs[4200][1] {
		t.Fatalf("expected sorted session IDs, got %+v", procs[4200])
	}
}

func TestManagerAutoReviewAndHandoffFlows(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	bus := newFakeBus()

	var mu sync.Mutex
	runtimes := map[domain.SessionID]*autoReviewFakeRuntime{}
	factory := &funcFactory{
		start: func(_ context.Context, req StartRequest) (AgentRuntime, error) {
			rt := &autoReviewFakeRuntime{fakeRuntime: newFakeRuntime("n-" + string(req.SessionID))}
			mu.Lock()
			runtimes[req.SessionID] = rt
			mu.Unlock()
			return rt, nil
		},
	}
	m := NewManager(ManagerConfig{Repo: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)

	src, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPermissionMode(ctx, rev.ID, "read-only"); err != nil {
		t.Fatal(err)
	}

	if err := m.ClaimAutoReview(ctx, src.ID, rev.ID); err != nil {
		t.Fatalf("ClaimAutoReview = %v", err)
	}
	if err := m.ClaimAutoReview(ctx, src.ID, rev.ID); !errors.Is(err, domain.ErrSessionBusy) {
		t.Fatalf("duplicate ClaimAutoReview = %v", err)
	}

	// Mode guards on AutoReviewTurn.
	if _, err := m.SetPermissionMode(ctx, rev.ID, "full-access"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AutoReviewTurn(ctx, rev.ID, rev.ID, "review"); err == nil {
		t.Fatal("expected error when reviewer is not read-only")
	}
	if _, err := m.SetPermissionMode(ctx, rev.ID, "read-only"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPermissionMode(ctx, src.ID, "read-only"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AutoReviewTurn(ctx, src.ID, rev.ID, "apply"); err == nil {
		t.Fatal("expected error when implementation session is read-only")
	}
	if _, err := m.SetPermissionMode(ctx, src.ID, "full-access"); err != nil {
		t.Fatal(err)
	}

	runTurn := func(result domain.TurnResult) (string, error) {
		factory.mu.Lock()
		factory.start = func(_ context.Context, req StartRequest) (AgentRuntime, error) {
			rt := &autoReviewFakeRuntime{fakeRuntime: newFakeRuntime("n-" + string(req.SessionID))}
			rt.onAutoReview = func(turn domain.TurnID, _ string, done chan<- domain.TurnResult) error {
				go func() {
					rt.events <- domain.Event{SessionID: req.SessionID, Type: domain.EventTurnStarted}
					rt.events <- domain.Event{SessionID: req.SessionID, Type: domain.EventTurnEnded, Result: &result}
					done <- result
				}()
				return nil
			}
			mu.Lock()
			runtimes[req.SessionID] = rt
			mu.Unlock()
			return rt, nil
		}
		factory.mu.Unlock()
		mu.Lock()
		if existing := runtimes[rev.ID]; existing != nil {
			existing.onAutoReview = func(turn domain.TurnID, _ string, done chan<- domain.TurnResult) error {
				go func() {
					existing.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnStarted}
					existing.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnEnded, Result: &result}
					done <- result
				}()
				return nil
			}
		}
		mu.Unlock()
		return m.AutoReviewTurn(ctx, rev.ID, rev.ID, "check diff")
	}

	if txt, err := runTurn(domain.TurnResult{Text: "LGTM"}); err != nil || txt != "LGTM" {
		t.Fatalf("AutoReviewTurn ok = %q, %v", txt, err)
	}
	if _, err := runTurn(domain.TurnResult{Stopped: true}); !errors.Is(err, ErrAutoReviewTurnStopped) {
		t.Fatalf("AutoReviewTurn stopped = %v", err)
	}
	if _, err := runTurn(domain.TurnResult{IsError: true, Error: "boom"}); err == nil {
		t.Fatal("expected AutoReviewTurn error")
	}

	m.ReleaseAutoReview(src.ID, rev.ID)

	mu.Lock()
	revRT := runtimes[rev.ID]
	mu.Unlock()
	revRT.onHandoff = func(turn domain.TurnID, _ string, done chan<- domain.TurnResult) error {
		go func() {
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnStarted}
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnEnded}
			done <- domain.TurnResult{Text: "handoff summary"}
		}()
		return nil
	}
	if txt, err := m.ReviewHandoff(ctx, rev.ID, "summarize"); err != nil || txt != "handoff summary" {
		t.Fatalf("ReviewHandoff ok = %q, %v", txt, err)
	}
	revRT.onHandoff = func(turn domain.TurnID, _ string, done chan<- domain.TurnResult) error {
		go func() {
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnStarted}
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnEnded}
			done <- domain.TurnResult{Stopped: true}
		}()
		return nil
	}
	if _, err := m.ReviewHandoff(ctx, rev.ID, "summarize"); err == nil {
		t.Fatal("expected ReviewHandoff stopped error")
	}
	revRT.onHandoff = func(turn domain.TurnID, _ string, done chan<- domain.TurnResult) error {
		go func() {
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnStarted}
			revRT.events <- domain.Event{SessionID: rev.ID, Type: domain.EventTurnEnded}
			done <- domain.TurnResult{IsError: true, Error: "fail"}
		}()
		return nil
	}
	if _, err := m.ReviewHandoff(ctx, rev.ID, "summarize"); err == nil {
		t.Fatal("expected ReviewHandoff failed error")
	}
	if err := m.ClaimAutoReview(ctx, "missing", rev.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("ClaimAutoReview missing = %v", err)
	}
	if _, err := m.AutoReviewTurn(ctx, "missing", rev.ID, "hi"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("AutoReviewTurn missing = %v", err)
	}
}

type fakeQueueRepo struct {
	mu       sync.Mutex
	queues   map[domain.SessionID][]QueuedMessage
	current  bool
	canceled []domain.SessionID
}

func (r *fakeQueueRepo) AddQueuedMessage(_ context.Context, id domain.SessionID, msg QueuedMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queues[id] = append(r.queues[id], msg)
	return nil
}
func (r *fakeQueueRepo) ListQueuedMessages(_ context.Context, id domain.SessionID) ([]QueuedMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]QueuedMessage(nil), r.queues[id]...), nil
}
func (r *fakeQueueRepo) TakeQueuedMessage(_ context.Context, id domain.SessionID, key string) (*QueuedMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.queues[id]
	for i, m := range list {
		if m.ID == key {
			r.queues[id] = append(list[:i], list[i+1:]...)
			cp := m
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *fakeQueueRepo) ClaimQueuedMessage(_ context.Context, id domain.SessionID) (*QueuedMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.queues[id] {
		if r.queues[id][i].State == QueueWaiting {
			r.queues[id][i].State = QueueSending
			cp := r.queues[id][i]
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *fakeQueueRepo) FinishQueuedMessage(_ context.Context, id domain.SessionID, msgID string, state QueueState, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.queues[id]
	for i, m := range list {
		if m.ID == msgID {
			if state == "" {
				r.queues[id] = append(list[:i], list[i+1:]...)
			} else {
				list[i].State = state
				list[i].Error = reason
			}
			break
		}
	}
	return nil
}
func (r *fakeQueueRepo) RecoverQueuedMessages(context.Context) error { return nil }
func (r *fakeQueueRepo) QueuedSessionIDs(context.Context) ([]domain.SessionID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []domain.SessionID
	for id, list := range r.queues {
		if len(list) > 0 {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
func (r *fakeQueueRepo) ScheduledMessageCurrent(context.Context, domain.SessionID, string, string) (bool, error) {
	return r.current, nil
}
func (r *fakeQueueRepo) CancelScheduledMessages(_ context.Context, id domain.SessionID, _ string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.canceled = append(r.canceled, id)
	return true, nil
}

func TestMessageQueueRestoreTakeWatchAndScheduledSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := newMemRepo()
	bus := newFakeBus()
	factory := &funcFactory{
		start: func(_ context.Context, req StartRequest) (AgentRuntime, error) {
			return newFakeRuntime("n-" + string(req.SessionID)), nil
		},
	}
	m := NewManager(ManagerConfig{Repo: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)

	s, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	claudeSess, err := m.CreateSession(ctx, domain.AgentClaude, "/repo")
	if err != nil {
		t.Fatal(err)
	}

	qRepo := &fakeQueueRepo{queues: map[domain.SessionID][]QueuedMessage{}, current: false}
	q := NewMessageQueue(ctx, m, qRepo)

	if _, err := q.Add(ctx, claudeSess.ID, "hi", nil); !errors.Is(err, ErrInvalidQueuedMessage) {
		t.Fatalf("Add claude = %v", err)
	}
	if _, err := q.Add(ctx, s.ID, "   ", nil); !errors.Is(err, ErrInvalidQueuedMessage) {
		t.Fatalf("Add empty = %v", err)
	}

	if _, err := q.ScheduledTarget(ctx, claudeSess.ID); !errors.Is(err, ErrInvalidScheduledTask) {
		t.Fatalf("ScheduledTarget claude = %v", err)
	}
	if _, err := q.ScheduledTarget(ctx, s.ID); err != nil {
		t.Fatalf("ScheduledTarget native = %v", err)
	}
	if err := q.ResolveTurnModel(ctx, s.ID, "codex:gpt-5", "high"); err == nil {
		t.Fatal("expected error from ResolveTurnModel without resolver")
	}

	qRepo.queues[s.ID] = []QueuedMessage{{ID: "m1", Text: "first", State: QueueWaiting}}
	taken, err := q.Take(ctx, s.ID, "m1")
	if err != nil || taken == nil || taken.ID != "m1" {
		t.Fatalf("Take = %+v, %v", taken, err)
	}

	qRepo.queues[s.ID] = []QueuedMessage{{ID: "sched-stale", Text: "run", State: QueueWaiting, Scheduled: true}}
	if err := q.Restore(); err != nil {
		t.Fatal(err)
	}
	q.NotifyScheduled(s.ID)

	evCh := make(chan domain.Event, 4)
	doneWatch := make(chan struct{})
	go func() {
		defer close(doneWatch)
		q.Watch(evCh)
	}()
	evCh <- domain.Event{SessionID: s.ID, Type: domain.EventTurnEnded}
	evCh <- domain.Event{SessionID: s.ID, Type: domain.EventAutoReviewFinished, Review: &domain.AutoReviewNotice{SourceID: claudeSess.ID}}
	close(evCh)
	<-doneWatch

	q.cancelUnavailableScheduledMessages(claudeSess.ID)
	qRepo.mu.Lock()
	canceledCount := len(qRepo.canceled)
	qRepo.mu.Unlock()
	if canceledCount == 0 {
		t.Fatal("expected CancelScheduledMessages to be called")
	}
}

func TestNativeChildSendWaitInterruptAndModels(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	bus := newFakeBus()
	factory := &funcFactory{
		start: func(_ context.Context, req StartRequest) (AgentRuntime, error) {
			return newFakeRuntime("n-" + string(req.SessionID)), nil
		},
	}
	m := NewManager(ManagerConfig{Repo: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)

	parent, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	childSnap := domain.SessionSnapshot{
		ID:       "child-1",
		Agent:    domain.AgentNative,
		Cwd:      "/repo",
		ParentID: parent.ID,
		Status:   domain.StatusIdle,
	}
	if err := repo.Save(ctx, childSnap); err != nil {
		t.Fatal(err)
	}

	ca := m.ChildAgents(nil)
	if _, err := ca.Send(ctx, parent.ID, childSnap.ID, "   "); err == nil {
		t.Fatal("expected empty message error")
	}
	msg, err := ca.Send(ctx, parent.ID, childSnap.ID, "work on it")
	if err != nil || msg != "Child started" {
		t.Fatalf("Send idle = %q, %v", msg, err)
	}
	out, err := ca.Wait(ctx, parent.ID, childSnap.ID, 15*time.Millisecond)
	if err != nil || out.Status != "running" {
		t.Fatalf("Wait timeout = %+v, %v", out, err)
	}
	msg, err = ca.Send(ctx, parent.ID, childSnap.ID, "adjust plan")
	if err != nil || msg != "Guidance queued" {
		t.Fatalf("Send running = %q, %v", msg, err)
	}
	if err := ca.Interrupt(ctx, parent.ID, childSnap.ID); err != nil {
		t.Fatalf("Interrupt = %v", err)
	}
	if _, err := ca.Models(ctx, parent.ID, domain.AgentKind("bogus")); !errors.Is(err, ErrInvalidNativeDelegation) {
		t.Fatalf("Models invalid = %v", err)
	}
	mca := managerChildAgents{manager: m}
	if o := mca.outcomeFromResult(ctx, childSnap, domain.TurnResult{InterruptionReason: "stopped"}); o.Status != "interrupted" {
		t.Fatalf("interrupted outcome = %+v", o)
	}
	if o := mca.outcomeFromResult(ctx, childSnap, domain.TurnResult{IsError: true, Error: "err"}); o.Status != "failed" {
		t.Fatalf("failed outcome = %+v", o)
	}
}

func TestManagerStepLimitTodosAndJobsEvents(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	bus := newFakeBus()
	var rt *fakeRuntime
	factory := &funcFactory{
		start: func(_ context.Context, _ StartRequest) (AgentRuntime, error) {
			rt = newFakeRuntime("n-step")
			return rt, nil
		},
	}
	m := NewManager(ManagerConfig{Repo: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)

	s, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SendMessage(ctx, s.ID, "start"); err != nil {
		t.Fatal(err)
	}

	// SetStepLimit invalid, ok (marks restart), and save failure rollback.
	if _, err := m.SetStepLimit(ctx, s.ID, -1); err == nil {
		t.Fatal("expected invalid step limit error")
	}
	if snap, err := m.SetStepLimit(ctx, s.ID, 42); err != nil || snap.StepLimit != 42 {
		t.Fatalf("SetStepLimit 42 = %+v, %v", snap, err)
	}
	repo.mu.Lock()
	repo.saveErr = errors.New("disk full")
	repo.mu.Unlock()
	if _, err := m.SetStepLimit(ctx, s.ID, 55); err == nil {
		t.Fatal("expected SetStepLimit save error")
	}
	if _, err := m.SetModel(ctx, s.ID, "codex:gpt-5", "high"); err == nil {
		t.Fatal("expected SetModel save error")
	}
	repo.mu.Lock()
	repo.saveErr = nil
	repo.mu.Unlock()

	// Emit EventTodo and EventJobs through the runtime event stream.
	rt.events <- domain.Event{
		SessionID: s.ID,
		Type:      domain.EventTodo,
		Todos:     []domain.TodoItem{{Content: "check", Status: domain.TodoPending}},
	}
	rt.events <- domain.Event{
		SessionID: s.ID,
		Type:      domain.EventJobs,
		Jobs:      []domain.Job{{ID: "j1", Kind: "bash", Label: "ls", Status: domain.JobRunning}},
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		snap, err := m.GetSession(ctx, s.ID)
		if err == nil && len(snap.Todos) == 1 && len(snap.Jobs) == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for EventTodo and EventJobs to update session snapshot")
}
