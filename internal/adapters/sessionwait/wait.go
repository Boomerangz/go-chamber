// Package sessionwait waits for a session turn to finish or open a new request.
package sessionwait

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	DefaultTimeout = 2 * time.Minute
	MaxTimeout     = 30 * time.Minute
	DefaultRecheck = 5 * time.Second
)

type Sessions interface {
	GetSession(context.Context, domain.SessionID) (domain.SessionSnapshot, error)
	PendingRequests(context.Context) []domain.Request
}

type Events interface {
	Subscribe() *hub.Subscriber
	History(domain.SessionID, domain.Seq) []domain.Event
}

type RequestView struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	Payload any    `json:"payload,omitempty"`
}

type Result struct {
	Status     string             `json:"status"`
	Seq        domain.Seq         `json:"seq"`
	Final      string             `json:"final,omitempty"`
	Error      string             `json:"error,omitempty"`
	Requests   []RequestView      `json:"requests,omitempty"`
	Activity   []string           `json:"activity,omitempty"`
	TurnResult *domain.TurnResult `json:"-"`
}

type Options struct {
	SinceSeq   domain.Seq
	Timeout    time.Duration
	MaxWait    time.Duration
	Recheck    time.Duration
	Done       <-chan struct{}
	OnEvent    func(domain.Event)
	ActivityN  int
}

type Waiter struct {
	Sessions Sessions
	Events   Events
}

func (w Waiter) Wait(ctx context.Context, id domain.SessionID, opts Options) (Result, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	maxWait := opts.MaxWait
	if maxWait <= 0 {
		maxWait = MaxTimeout
	}
	recheckEvery := opts.Recheck
	if recheckEvery <= 0 {
		recheckEvery = DefaultRecheck
	}

	sub := w.Events.Subscribe()
	defer sub.Close()

	deadline := time.NewTimer(min(timeout, maxWait))
	defer deadline.Stop()
	recheck := time.NewTicker(recheckEvery)
	defer recheck.Stop()

	for {
		out, done, err := w.Check(ctx, id, opts.SinceSeq, false, opts.ActivityN)
		if err != nil || done {
			return out, err
		}
		if !sleep(ctx, sub, id, deadline.C, recheck.C, opts.Done, opts.OnEvent) {
			out, _, err := w.Check(ctx, id, opts.SinceSeq, true, opts.ActivityN)
			return out, err
		}
	}
}

func sleep(ctx context.Context, sub *hub.Subscriber, id domain.SessionID, deadline, recheck <-chan time.Time, done <-chan struct{}, onEvent func(domain.Event)) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-done:
			return false
		case <-deadline:
			return false
		case <-recheck:
			return true
		case ev := <-sub.Events():
			if ev.SessionID != id {
				continue
			}
			if onEvent != nil {
				onEvent(ev)
			}
			switch ev.Type {
			case domain.EventTurnEnded, domain.EventRequestOpened, domain.EventRequestResolved, domain.EventSessionState, domain.EventSessionRemoved:
				return true
			}
		}
	}
}

func (w Waiter) Check(ctx context.Context, id domain.SessionID, since domain.Seq, last bool, activityN int) (Result, bool, error) {
	snap, err := w.Sessions.GetSession(ctx, id)
	if err != nil {
		return Result{}, true, err
	}
	if activityN <= 0 {
		activityN = 20
	}
	events := w.Events.History(id, since)
	t := domain.Fold(events)
	out := Result{
		Status:     string(snap.Status),
		Seq:        lastSeq(events, since),
		Activity:   t.Activity(activityN),
		TurnResult: t.Result,
	}
	if reqs := w.pending(ctx, id); len(reqs) > 0 && (last || openedIn(events, reqs)) {
		out.Status = "needs_answer"
		for _, r := range reqs {
			out.Requests = append(out.Requests, requestOf(r))
		}
		return out, true, nil
	}
	if snap.Status == domain.StatusRunning {
		return out, false, nil
	}
	out.Final = t.Final()
	if r := t.Result; r != nil && r.IsError {
		out.Error = r.Error
	}
	if snap.Status == domain.StatusInterrupted {
		out.Error = cmp.Or(out.Error, string(snap.Interruption.Reason))
	}
	return out, true, nil
}

func (w Waiter) pending(ctx context.Context, id domain.SessionID) []domain.Request {
	all := w.Sessions.PendingRequests(ctx)
	var out []domain.Request
	for _, r := range all {
		if r.SessionID == id {
			out = append(out, r)
		}
	}
	return out
}

func lastSeq(events []domain.Event, fallback domain.Seq) domain.Seq {
	if len(events) == 0 {
		return fallback
	}
	return events[len(events)-1].Seq
}

func openedIn(events []domain.Event, reqs []domain.Request) bool {
	for _, ev := range events {
		if ev.Type != domain.EventRequestOpened || ev.Request == nil {
			continue
		}
		for _, r := range reqs {
			if r.ID == ev.Request.ID {
				return true
			}
		}
	}
	return false
}

func requestOf(r domain.Request) RequestView {
	v := RequestView{ID: string(r.ID), Kind: string(r.Kind), Title: r.Title, Prompt: r.Prompt}
	if len(r.Payload) > 0 {
		_ = json.Unmarshal(r.Payload, &v.Payload)
	}
	return v
}
