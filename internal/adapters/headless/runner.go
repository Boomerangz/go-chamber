// Package headless runs one-shot non-interactive prompts against app.Manager.
package headless

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/sessionwait"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	ExitOK          = 0
	ExitError       = 1
	ExitInvalidArgs = 2
	ExitLockOrStart = 3
	ExitNeedsAnswer = 4
	ExitTimeout     = 5
	ExitCancelled   = 6
)

type Sessions interface {
	CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SendMessage(ctx context.Context, id domain.SessionID, text string) error
	Interrupt(ctx context.Context, id domain.SessionID) error
	RespondRequest(ctx context.Context, id domain.SessionID, reqID domain.RequestID, ans app.RequestAnswer) error
	PendingRequests(ctx context.Context) []domain.Request
	SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error)
	SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error)
}

type Events interface {
	Subscribe() *hub.Subscriber
	History(domain.SessionID, domain.Seq) []domain.Event
	LastSeq(domain.SessionID) domain.Seq
}

type Options struct {
	SessionID      domain.SessionID
	Agent          domain.AgentKind
	Cwd            string
	Model          string
	Effort         string
	Preset         string
	StepLimit      int
	PermissionMode string
	Prompt         string
	Output         string // text | json | stream
	RequestPolicy  string // fail | deny
	Timeout        time.Duration
}

type JSONResult struct {
	SessionID domain.SessionID          `json:"sessionId"`
	Status    string                    `json:"status"`
	Final     string                    `json:"final,omitempty"`
	Error     string                    `json:"error,omitempty"`
	Result    *domain.TurnResult        `json:"result,omitempty"`
	Requests  []sessionwait.RequestView `json:"requests,omitempty"`
}

func Run(ctx context.Context, sessions Sessions, events Events, opts Options, stdout, stderr io.Writer) int {
	if opts.Output == "" {
		opts.Output = "text"
	}
	if opts.RequestPolicy == "" {
		opts.RequestPolicy = "fail"
	}
	switch opts.Output {
	case "text", "json", "stream":
	default:
		_, _ = fmt.Fprintf(stderr, "go-chamber: invalid -output %q (expected text, json, or stream)\n", opts.Output)
		return ExitInvalidArgs
	}
	switch opts.RequestPolicy {
	case "fail", "deny":
	default:
		_, _ = fmt.Fprintf(stderr, "go-chamber: invalid -request-policy %q (expected fail or deny)\n", opts.RequestPolicy)
		return ExitInvalidArgs
	}
	if strings.TrimSpace(opts.Prompt) == "" {
		_, _ = fmt.Fprintln(stderr, "go-chamber: prompt is required")
		return ExitInvalidArgs
	}

	var snap domain.SessionSnapshot
	var err error
	if opts.SessionID != "" {
		snap, err = sessions.GetSession(ctx, opts.SessionID)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return exitForError(err)
		}
		if opts.Agent != "" && opts.Agent != snap.Agent {
			_, _ = fmt.Fprintf(stderr, "go-chamber: session %s uses agent %s, not %s\n", snap.ID, snap.Agent, opts.Agent)
			return ExitInvalidArgs
		}
		if opts.Cwd != "" && opts.Cwd != snap.Cwd {
			_, _ = fmt.Fprintf(stderr, "go-chamber: session %s cwd is %s, not %s\n", snap.ID, snap.Cwd, opts.Cwd)
			return ExitInvalidArgs
		}
	} else {
		if opts.Agent == "" {
			_, _ = fmt.Fprintln(stderr, "go-chamber: -agent is required when creating a new session")
			return ExitInvalidArgs
		}
		if opts.Preset != "" {
			if withPreset, ok := sessions.(interface {
				CreateSessionWithPreset(context.Context, domain.AgentKind, string, string) (domain.SessionSnapshot, error)
			}); ok {
				snap, err = withPreset.CreateSessionWithPreset(ctx, opts.Agent, opts.Cwd, opts.Preset)
			} else {
				snap, err = sessions.CreateSession(ctx, opts.Agent, opts.Cwd)
			}
		} else {
			snap, err = sessions.CreateSession(ctx, opts.Agent, opts.Cwd)
		}
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return exitForError(err)
		}
	}

	if opts.Model != "" || opts.Effort != "" {
		snap, err = sessions.SetModel(ctx, snap.ID, opts.Model, opts.Effort)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return exitForError(err)
		}
	}
	if opts.StepLimit > 0 {
		if setter, ok := sessions.(interface {
			SetStepLimit(context.Context, domain.SessionID, int) (domain.SessionSnapshot, error)
		}); ok {
			snap, err = setter.SetStepLimit(ctx, snap.ID, opts.StepLimit)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
				return exitForError(err)
			}
		}
	}
	if opts.PermissionMode != "" {
		snap, err = sessions.SetPermissionMode(ctx, snap.ID, opts.PermissionMode)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return exitForError(err)
		}
	}

	if opts.Output != "stream" {
		_, _ = fmt.Fprintf(stderr, "session: %s\n", snap.ID)
	}

	baseline := events.LastSeq(snap.ID)
	sub := events.Subscribe()
	defer sub.Close()

	if err := sessions.SendMessage(ctx, snap.ID, opts.Prompt); err != nil {
		_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
		return exitForError(err)
	}

	runCtx := ctx
	var cancelTimeout context.CancelFunc
	timedOut := false
	if opts.Timeout > 0 {
		runCtx, cancelTimeout = context.WithTimeout(ctx, opts.Timeout)
		defer cancelTimeout()
	}

	lastPrintedSeq := baseline
	streamEvent := func(ev domain.Event) {
		if opts.Output != "stream" || ev.Seq <= lastPrintedSeq {
			return
		}
		lastPrintedSeq = ev.Seq
		b, _ := json.Marshal(ev)
		_, _ = stdout.Write(append(b, '\n'))
	}
	flushHistory := func() {
		for _, ev := range events.History(snap.ID, lastPrintedSeq) {
			streamEvent(ev)
		}
	}

	waiter := sessionwait.Waiter{Sessions: sessions, Events: events}
	for {
		res, done, err := waiter.Check(runCtx, snap.ID, baseline, false, 20)
		flushHistory()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "go-chamber: %v\n", err)
			return ExitError
		}
		if res.Status == "needs_answer" && len(res.Requests) > 0 {
			if opts.RequestPolicy == "deny" {
				for _, r := range res.Requests {
					_ = sessions.RespondRequest(runCtx, snap.ID, domain.RequestID(r.ID), app.RequestAnswer{
						Allow:   false,
						Message: "denied by headless request policy",
					})
				}
			} else {
				intCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = sessions.Interrupt(intCtx, snap.ID)
				cancel()
				return writeOutcome(opts.Output, stdout, stderr, JSONResult{
					SessionID: snap.ID,
					Status:    "needs_answer",
					Error:     "request requires human input",
					Requests:  res.Requests,
				}, ExitNeedsAnswer)
			}
		} else if done {
			code := ExitOK
			errText := res.Error
			if res.TurnResult != nil && res.TurnResult.Stopped {
				code = ExitCancelled
			} else if res.TurnResult != nil && res.TurnResult.IsError {
				code = ExitError
			} else if res.Status == string(domain.StatusInterrupted) {
				code = ExitCancelled
			}
			return writeOutcome(opts.Output, stdout, stderr, JSONResult{
				SessionID: snap.ID,
				Status:    res.Status,
				Final:     res.Final,
				Error:     errText,
				Result:    res.TurnResult,
			}, code)
		}

		select {
		case <-runCtx.Done():
			if ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				timedOut = true
			}
			intCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = sessions.Interrupt(intCtx, snap.ID)
			cancel()
			flushHistory()
			code := ExitCancelled
			msg := "interrupted"
			if timedOut {
				code = ExitTimeout
				msg = "timed out"
			}
			return writeOutcome(opts.Output, stdout, stderr, JSONResult{
				SessionID: snap.ID,
				Status:    "interrupted",
				Error:     msg,
			}, code)

		case ev := <-sub.Events():
			if ev.SessionID != snap.ID {
				continue
			}
			streamEvent(ev)
		case <-time.After(2 * time.Second):
		}
	}
}

func writeOutcome(format string, stdout, stderr io.Writer, res JSONResult, code int) int {
	switch format {
	case "json":
		b, _ := json.Marshal(res)
		_, _ = stdout.Write(append(b, '\n'))
	case "text":
		if res.Final != "" {
			_, _ = fmt.Fprintln(stdout, res.Final)
		}
		if res.Error != "" {
			_, _ = fmt.Fprintln(stderr, "go-chamber:", res.Error)
		}
	case "stream":
		if res.Error != "" {
			_, _ = fmt.Fprintln(stderr, "go-chamber:", res.Error)
		}
	}
	return code
}

func exitForError(err error) int {
	switch {
	case errors.Is(err, domain.ErrInvalidSession),
		errors.Is(err, domain.ErrInvalidModel),
		errors.Is(err, domain.ErrInvalidPermissionMode),
		errors.Is(err, app.ErrFolderNotFound):
		return ExitInvalidArgs
	default:
		return ExitError
	}
}
