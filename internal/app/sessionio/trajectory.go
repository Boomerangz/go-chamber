package sessionio

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	defaultTrajectoryTurns = 5
	maxTrajectoryTurns     = 10
	maxTrajectoryEvents    = 4000
	maxTrajectoryFieldByte = 32 << 10
)

type TrajectoryReader interface {
	ReadEvents(ctx context.Context, session domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error)
	ReadEventsBefore(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) ([]domain.Event, error)
	TurnStartSeqs(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) ([]domain.Seq, error)
}

type TrajectoryUsage struct {
	InputTokens  int64                 `json:"inputTokens,omitempty"`
	OutputTokens int64                 `json:"outputTokens,omitempty"`
	TotalTokens  int64                 `json:"totalTokens,omitempty"`
	Context      *domain.NativeContext `json:"context,omitempty"`
	CostUSD      float64               `json:"costUsd,omitempty"`
	Source       string                `json:"source,omitempty"` // turn.result | usage
	Reported     bool                  `json:"reported"`
}

type TrajectoryTurnResult struct {
	IsError            bool   `json:"isError,omitempty"`
	Stopped            bool   `json:"stopped,omitempty"`
	Error              string `json:"error,omitempty"`
	InterruptionReason string `json:"interruptionReason,omitempty"`
}

type TrajectoryRecord struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"`
	Name            string     `json:"name,omitempty"`
	Status          string     `json:"status,omitempty"`
	ParentID        string     `json:"parentId,omitempty"`
	AgentID         string     `json:"agentId,omitempty"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	EndedAt         *time.Time `json:"endedAt,omitempty"`
	DurationMs      *int64     `json:"durationMs,omitempty"`
	TTFTMs          *int64     `json:"ttftMs,omitempty"`
	WaitedMs        *int64     `json:"waitedMs,omitempty"`
	Input           string     `json:"input,omitempty"`
	InputTruncated  bool       `json:"inputTruncated,omitempty"`
	Output          string     `json:"output,omitempty"`
	OutputTruncated bool       `json:"outputTruncated,omitempty"`
	OutputBytes     int        `json:"outputBytes,omitempty"`
	ExitCode        *int       `json:"exitCode,omitempty"`
	Path            string     `json:"path,omitempty"`
	Diff            string     `json:"diff,omitempty"`
	DiffTruncated   bool       `json:"diffTruncated,omitempty"`
}

type TrajectoryTurn struct {
	Key        string                `json:"key"`
	Number     int                   `json:"number"`
	StartedAt  *time.Time            `json:"startedAt,omitempty"`
	EndedAt    *time.Time            `json:"endedAt,omitempty"`
	DurationMs *int64                `json:"durationMs,omitempty"`
	Status     string                `json:"status"`
	Result     *TrajectoryTurnResult `json:"result,omitempty"`
	Usage      TrajectoryUsage       `json:"usage"`
	Records    []TrajectoryRecord    `json:"records"`
	Truncated  bool                  `json:"truncated,omitempty"`
}

type TrajectoryPage struct {
	Turns   []TrajectoryTurn `json:"turns"`
	Before  domain.Seq       `json:"before"`
	HasMore bool             `json:"hasMore"`
	LastSeq domain.Seq       `json:"lastSeq"`
}

type Trajectory struct {
	sessions SessionSnapshotReader
	reader   TrajectoryReader
	lastSeq  SessionLastSeqReader
}

func NewTrajectory(sessions SessionSnapshotReader, reader TrajectoryReader, lastSeq SessionLastSeqReader) *Trajectory {
	return &Trajectory{sessions: sessions, reader: reader, lastSeq: lastSeq}
}

func (t *Trajectory) Get(ctx context.Context, sessionID domain.SessionID, before domain.Seq, limit int) (TrajectoryPage, error) {
	if _, err := t.sessions.Get(ctx, sessionID); err != nil {
		return TrajectoryPage{}, err
	}
	if limit <= 0 {
		limit = defaultTrajectoryTurns
	}
	if limit > maxTrajectoryTurns {
		limit = maxTrajectoryTurns
	}
	last := t.lastSeq.LastSeq(sessionID)
	if last == 0 {
		return TrajectoryPage{Turns: []TrajectoryTurn{}, LastSeq: 0}, nil
	}

	starts, err := t.reader.TurnStartSeqs(ctx, sessionID, before, limit+1)
	if err != nil {
		return TrajectoryPage{}, err
	}

	hasMore := false
	var minStart domain.Seq
	if len(starts) > limit {
		hasMore = true
		minStart = starts[limit-1]
	} else if len(starts) > 0 {
		minStart = starts[len(starts)-1]
	}

	var events []domain.Event
	appendEvent := func(ev domain.Event) {
		if ev.Type == domain.EventTextDelta && ev.Delta != nil && len(events) > 0 {
			prev := &events[len(events)-1]
			if prev.Type == domain.EventTextDelta && prev.Delta != nil && prev.Delta.ItemID == ev.Delta.ItemID {
				if len(prev.Delta.Text) <= maxTrajectoryFieldByte {
					merged := *prev.Delta
					merged.Text += ev.Delta.Text
					prev.Delta = &merged
				}
				return
			}
		}
		events = append(events, ev)
	}
	if minStart > 0 {
		after := minStart - 1
		for {
			page, err := t.reader.ReadEvents(ctx, sessionID, after, 500)
			if err != nil {
				return TrajectoryPage{}, err
			}
			if len(page) == 0 {
				break
			}
			prevAfter := after
			reachedBefore := false
			for _, ev := range page {
				if before > 0 && ev.Seq >= before {
					reachedBefore = true
					break
				}
				appendEvent(ev)
				after = ev.Seq
				if len(events) >= maxTrajectoryEvents {
					break
				}
			}
			if reachedBefore || after == prevAfter || len(events) >= maxTrajectoryEvents || (before > 0 && after >= before-1) || after >= last {
				break
			}
		}
	} else {
		events, err = t.reader.ReadEventsBefore(ctx, sessionID, before, maxTrajectoryEvents)
		if err != nil {
			return TrajectoryPage{}, err
		}
		if len(events) > 0 && events[0].Seq > 1 {
			hasMore = true
		}
	}

	turns := projectTrajectory(events)
	if len(events) >= maxTrajectoryEvents && len(turns) > 0 {
		hasMore = true
		turns[len(turns)-1].Truncated = true
	}
	var nextBefore domain.Seq
	if minStart > 0 {
		nextBefore = minStart
	} else if len(events) > 0 {
		nextBefore = events[0].Seq
	}
	return TrajectoryPage{
		Turns:   turns,
		Before:  nextBefore,
		HasMore: hasMore,
		LastSeq: last,
	}, nil
}

func projectTrajectory(events []domain.Event) []TrajectoryTurn {
	if len(events) == 0 {
		return []TrajectoryTurn{}
	}

	type itemAcc struct {
		rec        TrajectoryRecord
		deltas     strings.Builder
		firstDelta *time.Time
		hasText    bool
	}

	turns := []TrajectoryTurn{}
	var cur *TrajectoryTurn
	var items map[domain.ItemID]*itemAcc
	var itemOrder []domain.ItemID
	var reqs map[domain.RequestID]*TrajectoryRecord
	var reqOrder []domain.RequestID

	flushTurn := func() {
		if cur == nil {
			return
		}
		for _, id := range itemOrder {
			acc := items[id]
			if acc.rec.Output == "" && acc.deltas.Len() > 0 {
				acc.rec.Output, acc.rec.OutputTruncated, acc.rec.OutputBytes = clipTrajectoryText(acc.deltas.String())
			}
			if acc.rec.StartedAt != nil && acc.rec.EndedAt != nil {
				ms := acc.rec.EndedAt.Sub(*acc.rec.StartedAt).Milliseconds()
				if ms >= 0 {
					acc.rec.DurationMs = &ms
				}
			}
			if acc.rec.StartedAt != nil && acc.firstDelta != nil {
				ms := acc.firstDelta.Sub(*acc.rec.StartedAt).Milliseconds()
				if ms >= 0 {
					acc.rec.TTFTMs = &ms
				}
			}
			cur.Records = append(cur.Records, acc.rec)
		}
		for _, rid := range reqOrder {
			cur.Records = append(cur.Records, *reqs[rid])
		}
		if cur.StartedAt != nil && cur.EndedAt != nil {
			ms := cur.EndedAt.Sub(*cur.StartedAt).Milliseconds()
			if ms >= 0 {
				cur.DurationMs = &ms
			}
		}
		turns = append(turns, *cur)
		cur = nil
	}

	ensureTurn := func(key string, num int, at time.Time) {
		if cur != nil {
			return
		}
		var ts *time.Time
		if !at.IsZero() {
			t := at
			ts = &t
		}
		cur = &TrajectoryTurn{
			Key:       key,
			Number:    num,
			StartedAt: ts,
			Status:    "running",
			Records:   []TrajectoryRecord{},
		}
		items = make(map[domain.ItemID]*itemAcc)
		itemOrder = nil
		reqs = make(map[domain.RequestID]*TrajectoryRecord)
		reqOrder = nil
	}

	turnCounter := 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventTurnStarted:
			flushTurn()
			turnCounter++
			ensureTurn(
				fmt.Sprintf("turn-%d", ev.Seq),
				turnCounter,
				ev.At,
			)
		case domain.EventTurnEnded:
			ensureTurn("turn-0", turnCounter, ev.At)
			if !ev.At.IsZero() {
				t := ev.At
				cur.EndedAt = &t
			}
			cur.Status = "completed"
			if ev.Result != nil {
				cur.Result = &TrajectoryTurnResult{
					IsError:            ev.Result.IsError,
					Stopped:            ev.Result.Stopped,
					Error:              ev.Result.Error,
					InterruptionReason: string(ev.Result.InterruptionReason),
				}
				if ev.Result.Stopped {
					cur.Status = "stopped"
				} else if ev.Result.InterruptionReason != "" {
					cur.Status = "interrupted"
				} else if ev.Result.IsError {
					cur.Status = "failed"
				}
				if ev.Result.InputTokens > 0 || ev.Result.OutputTokens > 0 || ev.Result.CostUSD > 0 {
					prevContext := cur.Usage.Context
					cur.Usage = TrajectoryUsage{
						InputTokens:  ev.Result.InputTokens,
						OutputTokens: ev.Result.OutputTokens,
						TotalTokens:  ev.Result.InputTokens + ev.Result.OutputTokens,
						Context:      prevContext,
						CostUSD:      ev.Result.CostUSD,
						Source:       "turn.result",
						Reported:     true,
					}
				}
			}
			flushTurn()
		case domain.EventUsage:
			if ev.Usage != nil {
				ensureTurn("turn-0", turnCounter, ev.At)
				ctxUsage := ev.Usage.Context
				if ctxUsage == nil {
					ctxUsage = cur.Usage.Context
				}
				cur.Usage = TrajectoryUsage{
					InputTokens:  ev.Usage.InputTokens,
					OutputTokens: ev.Usage.OutputTokens,
					TotalTokens:  ev.Usage.TotalTokens,
					Context:      ctxUsage,
					CostUSD:      ev.Usage.CostUSD,
					Source:       "usage",
					Reported:     true,
				}
			}
		case domain.EventTextDelta:
			if ev.Delta == nil {
				continue
			}
			ensureTurn("turn-0", turnCounter, ev.At)
			acc, ok := items[ev.Delta.ItemID]
			if !ok {
				acc = &itemAcc{rec: TrajectoryRecord{ID: "item:" + string(ev.Delta.ItemID), Kind: string(domain.ItemAssistantMessage)}}
				items[ev.Delta.ItemID] = acc
				itemOrder = append(itemOrder, ev.Delta.ItemID)
			}
			if acc.firstDelta == nil && !ev.At.IsZero() {
				t := ev.At
				acc.firstDelta = &t
			}
			acc.deltas.WriteString(ev.Delta.Text)
		case domain.EventItemUpdated:
			if ev.Item == nil {
				continue
			}
			ensureTurn("turn-0", turnCounter, ev.At)
			it := ev.Item
			acc, ok := items[it.ID]
			if !ok {
				var st *time.Time
				if !ev.At.IsZero() {
					t := ev.At
					st = &t
				}
				acc = &itemAcc{rec: TrajectoryRecord{
					ID:        "item:" + string(it.ID),
					Kind:      string(it.Kind),
					Name:      it.Name,
					ParentID:  string(it.ParentItemID),
					AgentID:   it.AgentID,
					StartedAt: st,
				}}
				items[it.ID] = acc
				itemOrder = append(itemOrder, it.ID)
			}
			acc.rec.Status = string(it.Status)
			if it.Name != "" {
				acc.rec.Name = it.Name
			}
			if it.AgentID != "" {
				acc.rec.AgentID = it.AgentID
			}
			if len(it.Input) > 0 {
				acc.rec.Input, acc.rec.InputTruncated, _ = clipTrajectoryText(string(it.Input))
			}
			if it.Text != "" {
				acc.rec.Output, acc.rec.OutputTruncated, acc.rec.OutputBytes = clipTrajectoryText(it.Text)
				acc.hasText = true
			}
			if it.ExitCode != nil {
				ec := *it.ExitCode
				acc.rec.ExitCode = &ec
			}
			if it.Path != "" {
				acc.rec.Path = it.Path
			}
			if it.Diff != "" {
				acc.rec.Diff, acc.rec.DiffTruncated, _ = clipTrajectoryText(it.Diff)
			}
			if it.Status.Terminal() && !ev.At.IsZero() {
				t := ev.At
				acc.rec.EndedAt = &t
			}
		case domain.EventRequestOpened:
			if ev.Request == nil {
				continue
			}
			ensureTurn("turn-0", turnCounter, ev.At)
			r := ev.Request
			var st *time.Time
			if !r.OpenedAt.IsZero() {
				t := r.OpenedAt
				st = &t
			} else if !ev.At.IsZero() {
				t := ev.At
				st = &t
			}
			reqs[r.ID] = &TrajectoryRecord{
				ID:        "req:" + string(r.ID),
				Kind:      "request",
				Name:      r.Title,
				Status:    "pending",
				StartedAt: st,
			}
			reqOrder = append(reqOrder, r.ID)
		case domain.EventRequestResolved:
			if ev.Request == nil {
				continue
			}
			ensureTurn("turn-0", turnCounter, ev.At)
			if rec, ok := reqs[ev.Request.ID]; ok {
				rec.Status = "resolved"
				if !ev.At.IsZero() {
					t := ev.At
					rec.EndedAt = &t
					if rec.StartedAt != nil {
						ms := t.Sub(*rec.StartedAt).Milliseconds()
						if ms >= 0 {
							rec.WaitedMs = &ms
						}
					}
				}
			}
		}
	}
	flushTurn()
	return turns
}

func clipTrajectoryText(s string) (string, bool, int) {
	total := len(s)
	if total <= maxTrajectoryFieldByte {
		return s, false, total
	}
	cut := s[:maxTrajectoryFieldByte]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut, true, total
}
