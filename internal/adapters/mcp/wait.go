package mcpapi

import (
	"cmp"
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/igorzygin/go-chamber/internal/adapters/sessionwait"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const defaultWait = 2 * time.Minute

type waitIn struct {
	SessionID      string     `json:"session_id"`
	SinceSeq       domain.Seq `json:"since_seq,omitempty" jsonschema:"seq returned by send_message or the previous wait"`
	TimeoutSeconds int        `json:"timeout_seconds,omitempty" jsonschema:"how long to block; 120 when omitted"`
}

type requestView struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// Payload is what the agent asked with: questions and their options.
	Payload any `json:"payload,omitempty"`
}

type waitOut struct {
	Status   string        `json:"status" jsonschema:"idle, needs_answer, running, interrupted or detached"`
	Seq      domain.Seq    `json:"seq" jsonschema:"pass as since_seq to the next wait"`
	Final    string        `json:"final,omitempty" jsonschema:"the agent's last message"`
	Error    string        `json:"error,omitempty"`
	Requests []requestView `json:"requests,omitempty"`
	Activity []string      `json:"activity,omitempty" jsonschema:"recent tool calls, one line each"`
}

func (s *Server) wait(ctx context.Context, req *sdk.CallToolRequest, in waitIn) (*sdk.CallToolResult, waitOut, error) {
	p := &progress{req: req}
	res, err := sessionwait.Waiter{
		Sessions: s.cfg.Sessions,
		Events:   s.cfg.Events,
	}.Wait(ctx, domain.SessionID(in.SessionID), sessionwait.Options{
		SinceSeq: in.SinceSeq,
		Timeout:  time.Duration(in.TimeoutSeconds) * time.Second,
		MaxWait:  s.cfg.MaxWait,
		Recheck:  s.cfg.Recheck,
		Done:     s.done,
		OnEvent:  func(ev domain.Event) { p.report(ctx, ev) },
	})
	if err != nil {
		return nil, waitOut{}, err
	}
	out := waitOut{
		Status:   res.Status,
		Seq:      res.Seq,
		Final:    res.Final,
		Error:    res.Error,
		Activity: res.Activity,
	}
	for _, r := range res.Requests {
		out.Requests = append(out.Requests, requestView{
			ID:      r.ID,
			Kind:    r.Kind,
			Title:   r.Title,
			Prompt:  r.Prompt,
			Payload: r.Payload,
		})
	}
	return nil, out, nil
}

// progress tells a client that asked for it what the session is doing
// while wait blocks.
type progress struct {
	req *sdk.CallToolRequest
	n   float64
}

func (p *progress) report(ctx context.Context, ev domain.Event) {
	token := p.req.Params.GetProgressToken()
	if token == nil {
		return
	}
	var msg string
	switch {
	case ev.Type == domain.EventItemUpdated && ev.Item != nil && ev.Item.Status.Terminal():
		msg = domain.TranscriptLine(*ev.Item, 160)
	case ev.Type == domain.EventRequestOpened && ev.Request != nil:
		msg = "needs an answer: " + cmp.Or(ev.Request.Title, string(ev.Request.Kind))
	}
	if msg == "" {
		return
	}
	p.n++
	_ = p.req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{
		ProgressToken: token,
		Progress:      p.n,
		Message:       msg,
	})
}
