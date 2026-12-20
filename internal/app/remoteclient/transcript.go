package remoteclient

import (
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// Transcript folds session events into an ordered, render-ready state for the
// single active session in the TUI.
type Transcript struct {
	Session        domain.SessionSnapshot
	Items          []domain.Item
	itemIndex      map[domain.ItemID]int
	Requests       map[domain.RequestID]domain.Request
	Expanded       map[domain.ItemID]bool
	ExpandAll      bool
	LastSeq        domain.Seq
	OldestSeq      domain.Seq
	HasMoreHistory bool
	LastUsage      *domain.Usage
	Quotas         map[domain.AgentKind]domain.QuotaSnapshot
	Todos          []domain.TodoItem
	Goal           *domain.Goal
}

func NewTranscript(sess domain.SessionSnapshot) *Transcript {
	return &Transcript{
		Session:   sess,
		itemIndex: make(map[domain.ItemID]int),
		Requests:  make(map[domain.RequestID]domain.Request),
		Expanded:  make(map[domain.ItemID]bool),
		Quotas:    make(map[domain.AgentKind]domain.QuotaSnapshot),
	}
}

// ApplyInitialPage loads the newest history page into an empty transcript.
func (t *Transcript) ApplyInitialPage(page HistoryPage) {
	t.HasMoreHistory = page.HasMore
	t.OldestSeq = 0
	for _, ev := range page.Events {
		if t.OldestSeq == 0 || (ev.Seq > 0 && ev.Seq < t.OldestSeq) {
			t.OldestSeq = ev.Seq
		}
		t.Apply(ev)
	}
}

// PrependPage inserts an older page of events ahead of existing items without
// duplicating items already present in the transcript.
func (t *Transcript) PrependPage(page HistoryPage) int {
	t.HasMoreHistory = page.HasMore
	if len(page.Events) == 0 {
		return 0
	}
	older := NewTranscript(t.Session)
	for _, ev := range page.Events {
		if t.OldestSeq == 0 || (ev.Seq > 0 && ev.Seq < t.OldestSeq) {
			t.OldestSeq = ev.Seq
		}
		older.Apply(ev)
	}
	added := 0
	merged := make([]domain.Item, 0, len(older.Items)+len(t.Items))
	seen := make(map[domain.ItemID]bool, len(t.Items))
	for _, it := range t.Items {
		seen[it.ID] = true
	}
	for _, it := range older.Items {
		if !seen[it.ID] {
			merged = append(merged, it)
			added++
		}
	}
	merged = append(merged, t.Items...)
	t.Items = merged
	t.rebuildIndex()
	return added
}

func (t *Transcript) rebuildIndex() {
	clear(t.itemIndex)
	for i, it := range t.Items {
		t.itemIndex[it.ID] = i
	}
}

// Apply folds a single normalized domain.Event into the transcript.
func (t *Transcript) Apply(ev domain.Event) {
	if ev.Type == domain.EventQuota && ev.Quota != nil {
		t.Quotas[ev.Quota.Agent] = *ev.Quota
		return
	}
	if ev.SessionID != "" && t.Session.ID != "" && ev.SessionID != t.Session.ID {
		return
	}
	if ev.Seq > t.LastSeq {
		t.LastSeq = ev.Seq
	}
	switch ev.Type {
	case domain.EventSessionState:
		if ev.Session != nil {
			t.Session = *ev.Session
		}
	case domain.EventTurnStarted:
		t.Session.Status = domain.StatusRunning
	case domain.EventTurnEnded:
		if ev.Result != nil && ev.Result.InterruptionReason != "" {
			t.Session.Status = domain.StatusInterrupted
		} else {
			t.Session.Status = domain.StatusIdle
		}
	case domain.EventItemUpdated:
		if ev.Item == nil {
			return
		}
		item := *ev.Item
		if idx, ok := t.itemIndex[item.ID]; ok {
			t.Items[idx] = item
		} else {
			t.itemIndex[item.ID] = len(t.Items)
			t.Items = append(t.Items, item)
		}
	case domain.EventTextDelta:
		if ev.Delta == nil {
			return
		}
		if idx, ok := t.itemIndex[ev.Delta.ItemID]; ok {
			t.Items[idx].AppendText(ev.Delta.Text)
		} else {
			item := domain.Item{
				ID:        ev.Delta.ItemID,
				SessionID: ev.SessionID,
				Kind:      domain.ItemAssistantMessage,
				Status:    domain.ItemStreaming,
			}
			item.AppendText(ev.Delta.Text)
			t.itemIndex[item.ID] = len(t.Items)
			t.Items = append(t.Items, item)
		}
	case domain.EventRequestOpened:
		if ev.Request != nil {
			t.Requests[ev.Request.ID] = *ev.Request
		}
	case domain.EventRequestResolved:
		if ev.Request != nil {
			delete(t.Requests, ev.Request.ID)
		}
	case domain.EventUsage:
		if ev.Usage != nil {
			u := *ev.Usage
			t.LastUsage = &u
		}
	case domain.EventTodo:
		t.Todos = append([]domain.TodoItem(nil), ev.Todos...)
	case domain.EventGoal:
		if ev.Goal != nil {
			g := *ev.Goal
			t.Goal = &g
		} else {
			t.Goal = nil
		}
	}
}

// PendingRequests returns pending requests for this session sorted oldest-first.
func (t *Transcript) PendingRequests() []domain.Request {
	out := make([]domain.Request, 0, len(t.Requests))
	for _, r := range t.Requests {
		if r.State == domain.RequestPending {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b domain.Request) int {
		if a.OpenedAt.Before(b.OpenedAt) {
			return -1
		}
		if a.OpenedAt.After(b.OpenedAt) {
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

// IsExpanded reports whether a collapsible item (tool/command/reasoning/file_change)
// should render its full body/diff.
func (t *Transcript) IsExpanded(id domain.ItemID) bool {
	if v, ok := t.Expanded[id]; ok {
		return v
	}
	return t.ExpandAll
}

// ToggleExpanded flips the expansion state of one item.
func (t *Transcript) ToggleExpanded(id domain.ItemID) {
	t.Expanded[id] = !t.IsExpanded(id)
}

// SetAllExpanded expands or collapses all collapsible items uniformly.
func (t *Transcript) SetAllExpanded(on bool) {
	t.ExpandAll = on
	clear(t.Expanded)
}
