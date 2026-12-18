package sessionio

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeTrajectoryRepo struct {
	fakeExportRepos
}

func (f *fakeTrajectoryRepo) ReadEventsBefore(_ context.Context, id domain.SessionID, before domain.Seq, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range f.events[id] {
		if before > 0 && ev.Seq >= before {
			continue
		}
		out = append(out, ev)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (f *fakeTrajectoryRepo) TurnStartSeqs(_ context.Context, id domain.SessionID, before domain.Seq, limit int) ([]domain.Seq, error) {
	var seqs []domain.Seq
	evs := f.events[id]
	for i := len(evs) - 1; i >= 0; i-- {
		ev := evs[i]
		if ev.Type != domain.EventTurnStarted {
			continue
		}
		if before > 0 && ev.Seq >= before {
			continue
		}
		seqs = append(seqs, ev.Seq)
		if len(seqs) >= limit {
			break
		}
	}
	return seqs, nil
}

func TestTrajectoryProjectionAndPagination(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	repo := &fakeTrajectoryRepo{
		fakeExportRepos: fakeExportRepos{
			sessions: map[domain.SessionID]domain.SessionSnapshot{
				"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp"},
			},
			events: map[domain.SessionID][]domain.Event{
				"s1": {
					{Seq: 1, SessionID: "s1", Type: domain.EventTurnStarted, At: t0},
					{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, At: t0.Add(10 * time.Millisecond), Item: &domain.Item{
						ID: "t1", Kind: domain.ItemCommand, Name: "bash", Status: domain.ItemStreaming,
					}},
					{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, At: t0.Add(110 * time.Millisecond), Item: &domain.Item{
						ID: "t1", Kind: domain.ItemCommand, Name: "bash", Text: "ok", Status: domain.ItemCompleted,
					}},
					{Seq: 4, SessionID: "s1", Type: domain.EventTurnEnded, At: t0.Add(200 * time.Millisecond), Result: &domain.TurnResult{
						InputTokens: 100, OutputTokens: 50, CostUSD: 0.01,
					}},
					{Seq: 5, SessionID: "s1", Type: domain.EventTurnStarted, At: t0.Add(time.Second)},
					{Seq: 6, SessionID: "s1", Type: domain.EventItemUpdated, At: t0.Add(1100 * time.Millisecond), Item: &domain.Item{
						ID: "a2", Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming,
					}},
					{Seq: 7, SessionID: "s1", Type: domain.EventTextDelta, At: t0.Add(1150 * time.Millisecond), Delta: &domain.Delta{ItemID: "a2", Text: "hi"}},
				},
			},
		},
	}

	traj := NewTrajectory(repo, repo, repo)
	page1, err := traj.Get(context.Background(), "s1", 0, 1)
	if err != nil {
		t.Fatalf("Get page 1: %v", err)
	}
	if !page1.HasMore || len(page1.Turns) != 1 || page1.Turns[0].Status != "running" || page1.Before != 5 {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if page1.Turns[0].Records[0].TTFTMs == nil || *page1.Turns[0].Records[0].TTFTMs != 50 {
		t.Fatalf("unexpected ttftMs: %+v", page1.Turns[0].Records[0].TTFTMs)
	}

	page2, err := traj.Get(context.Background(), "s1", page1.Before, 1)
	if err != nil {
		t.Fatalf("Get page 2: %v", err)
	}
	if page2.HasMore || len(page2.Turns) != 1 || page2.Turns[0].Status != "completed" || !page2.Turns[0].Usage.Reported {
		t.Fatalf("unexpected page2: %+v", page2)
	}
	if page2.Turns[0].Records[0].DurationMs == nil || *page2.Turns[0].Records[0].DurationMs != 100 {
		t.Fatalf("unexpected durationMs: %+v", page2.Turns[0].Records[0].DurationMs)
	}
}

func TestTrajectoryCoalescesDeltasAndPreservesUsageContext(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	var evs []domain.Event
	seq := domain.Seq(1)
	evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventTurnStarted, At: t0})
	seq++
	evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventItemUpdated, At: t0.Add(10 * time.Millisecond), Item: &domain.Item{
		ID: "a1", Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming,
	}})
	seq++
	for i := 0; i < 4500; i++ {
		evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventTextDelta, At: t0.Add(time.Duration(20+i) * time.Millisecond), Delta: &domain.Delta{ItemID: "a1", Text: "x"}})
		seq++
	}
	evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventUsage, At: t0.Add(5 * time.Second), Usage: &domain.Usage{
		InputTokens: 10, OutputTokens: 5, TotalTokens: 15, Context: &domain.NativeContext{Used: 15, Window: 1000},
	}})
	seq++
	evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventUsage, At: t0.Add(6 * time.Second), Usage: &domain.Usage{
		InputTokens: 200, OutputTokens: 80, TotalTokens: 280, Context: &domain.NativeContext{Used: 280, Window: 1000},
	}})
	seq++
	evs = append(evs, domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventTurnEnded, At: t0.Add(7 * time.Second), Result: &domain.TurnResult{
		InputTokens: 200, OutputTokens: 80, CostUSD: 0.05,
	}})

	repo := &fakeTrajectoryRepo{
		fakeExportRepos: fakeExportRepos{
			sessions: map[domain.SessionID]domain.SessionSnapshot{"s1": {ID: "s1", Agent: domain.AgentNative}},
			events:   map[domain.SessionID][]domain.Event{"s1": evs},
		},
	}
	traj := NewTrajectory(repo, repo, repo)
	page, err := traj.Get(context.Background(), "s1", 0, 5)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(page.Turns) != 1 || page.Turns[0].Truncated {
		t.Fatalf("expected 1 non-truncated turn after delta coalescing, got %+v", page.Turns)
	}
	u := page.Turns[0].Usage
	if u.InputTokens != 200 || u.Context == nil || u.Context.Used != 280 {
		t.Fatalf("expected updated usage and preserved Context, got %+v", u)
	}
	if page.Turns[0].Records[0].TTFTMs == nil || *page.Turns[0].Records[0].TTFTMs != 10 {
		t.Fatalf("expected TTFT from first delta (10ms), got %+v", page.Turns[0].Records[0].TTFTMs)
	}
}

func TestTrajectoryBeforeWithSeqGapTerminates(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	repo := &fakeTrajectoryRepo{
		fakeExportRepos: fakeExportRepos{
			sessions: map[domain.SessionID]domain.SessionSnapshot{"s1": {ID: "s1", Agent: domain.AgentNative}},
			events: map[domain.SessionID][]domain.Event{
				"s1": {
					{Seq: 1, SessionID: "s1", Type: domain.EventTurnStarted, At: t0},
					{Seq: 2, SessionID: "s1", Type: domain.EventTurnEnded, At: t0.Add(time.Second)},
					// Seq 3..4 missing (gap before seq 5)
					{Seq: 5, SessionID: "s1", Type: domain.EventTurnStarted, At: t0.Add(2 * time.Second)},
					{Seq: 6, SessionID: "s1", Type: domain.EventTurnEnded, At: t0.Add(3 * time.Second)},
				},
			},
		},
	}
	traj := NewTrajectory(repo, repo, repo)
	page, err := traj.Get(context.Background(), "s1", 5, 5)
	if err != nil {
		t.Fatalf("Get with gap: %v", err)
	}
	if len(page.Turns) != 1 || page.HasMore {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestTrajectoryOnlySessionStateReturnsEmptyNonNilTurns(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	snap := domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Status: domain.StatusIdle}
	repo := &fakeTrajectoryRepo{
		fakeExportRepos: fakeExportRepos{
			sessions: map[domain.SessionID]domain.SessionSnapshot{"s1": snap},
			events: map[domain.SessionID][]domain.Event{
				"s1": {
					{Seq: 1, SessionID: "s1", Type: domain.EventSessionState, At: t0, Session: &snap},
				},
			},
		},
	}
	traj := NewTrajectory(repo, repo, repo)
	page, err := traj.Get(context.Background(), "s1", 0, 5)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if page.Turns == nil {
		t.Fatalf("expected non-nil empty Turns slice (JSON []), got nil")
	}
	if len(page.Turns) != 0 {
		t.Fatalf("expected 0 turns, got %d", len(page.Turns))
	}
}
