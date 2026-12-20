package remotetransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// Client implements remoteclient.Backend on top of AdaptiveTransport.
type Client struct {
	transport *AdaptiveTransport
}

func (c *Client) doJSON(ctx context.Context, method, apiPath, query string, in, out any) error {
	var body []byte
	var headers map[string]string
	if in != nil {
		var err error
		body, err = json.Marshal(in)
		if err != nil {
			return err
		}
		headers = map[string]string{"Content-Type": "application/json"}
	}
	resp, err := c.transport.Do(ctx, rtcproto.APIRequest{
		Method:  method,
		Path:    apiPath,
		Query:   query,
		Headers: headers,
		Body:    body,
	})
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(resp.Body, &eb) == nil && eb.Error != "" {
			return fmt.Errorf("%s %s (%d): %s", method, apiPath, resp.Status, eb.Error)
		}
		msg := strings.TrimSpace(string(resp.Body))
		if msg == "" {
			msg = resp.Error
		}
		return fmt.Errorf("%s %s (%d): %s", method, apiPath, resp.Status, msg)
	}
	if out != nil && len(resp.Body) > 0 {
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, apiPath, err)
		}
	}
	return nil
}

func (c *Client) Health(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodGet, "/api/health", "", nil, nil)
}

func (c *Client) ListFolders(ctx context.Context, dir string, hidden bool) (app.FolderListing, error) {
	q := url.Values{}
	if dir != "" {
		q.Set("path", dir)
	}
	if hidden {
		q.Set("hidden", "1")
	}
	var out app.FolderListing
	err := c.doJSON(ctx, http.MethodGet, "/api/folders", q.Encode(), nil, &out)
	return out, err
}

func (c *Client) ListSessions(ctx context.Context) ([]domain.SessionSnapshot, error) {
	var out []domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions", "", nil, &out)
	return out, err
}

func (c *Client) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	var out domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(string(id)), "", nil, &out)
	return out, err
}

func (c *Client) CreateSession(ctx context.Context, params remoteclient.CreateSessionParams) (domain.SessionSnapshot, error) {
	var out domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/sessions", "", map[string]any{
		"agent":          params.Agent,
		"cwd":            params.Cwd,
		"model":          params.Model,
		"effort":         params.Effort,
		"permissionMode": params.PermissionMode,
	}, &out)
	return out, err
}

func (c *Client) SessionEventsPage(ctx context.Context, id domain.SessionID, before domain.Seq, limit int) (remoteclient.HistoryPage, error) {
	if limit <= 0 {
		limit = 100
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if before > 0 {
		q.Set("before", strconv.FormatInt(int64(before), 10))
	}
	var out remoteclient.HistoryPage
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(string(id))+"/events", q.Encode(), nil, &out)
	return out, err
}

func (c *Client) SessionEventsSince(ctx context.Context, id domain.SessionID, since domain.Seq) ([]domain.Event, error) {
	q := url.Values{"since": {strconv.FormatInt(int64(since), 10)}}
	var out []domain.Event
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(string(id))+"/events", q.Encode(), nil, &out)
	return out, err
}

func (c *Client) SendMessage(ctx context.Context, id domain.SessionID, text string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/messages", "", map[string]string{"text": text}, nil)
}

func (c *Client) Steer(ctx context.Context, id domain.SessionID, text string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/steer", "", map[string]string{"text": text}, nil)
}

func (c *Client) Interrupt(ctx context.Context, id domain.SessionID) error {
	return c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/interrupt", "", nil, nil)
}

func (c *Client) Continue(ctx context.Context, id domain.SessionID) error {
	return c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/continue", "", nil, nil)
}

func (c *Client) Fork(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	var out domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/fork", "", nil, &out)
	return out, err
}

func (c *Client) SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	var out domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/model", "", map[string]string{
		"model":  model,
		"effort": effort,
	}, &out)
	return out, err
}

func (c *Client) SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	var out domain.SessionSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(string(id))+"/permission-mode", "", map[string]string{
		"mode": mode,
	}, &out)
	return out, err
}

func (c *Client) ListModels(ctx context.Context, agent domain.AgentKind, cwd string) ([]app.ModelInfo, error) {
	q := url.Values{}
	if cwd != "" {
		q.Set("cwd", cwd)
	}
	var out []app.ModelInfo
	err := c.doJSON(ctx, http.MethodGet, "/api/agents/"+url.PathEscape(string(agent))+"/models", q.Encode(), nil, &out)
	return out, err
}

func (c *Client) PendingRequests(ctx context.Context) ([]domain.Request, error) {
	var out []domain.Request
	err := c.doJSON(ctx, http.MethodGet, "/api/requests", "", nil, &out)
	return out, err
}

func (c *Client) RespondRequest(ctx context.Context, id domain.SessionID, reqID domain.RequestID, answer app.RequestAnswer) error {
	behavior := "deny"
	if answer.Allow {
		behavior = "allow"
	}
	return c.doJSON(ctx, http.MethodPost,
		"/api/sessions/"+url.PathEscape(string(id))+"/requests/"+url.PathEscape(string(reqID)),
		"",
		map[string]any{
			"behavior":        behavior,
			"message":         answer.Message,
			"allowForSession": answer.AllowForSession,
			"answers":         answer.Answers,
			"content":         answer.Content,
		},
		nil,
	)
}

func (c *Client) CompleteFiles(ctx context.Context, id domain.SessionID, query string) ([]app.FileMatch, error) {
	q := url.Values{"q": {query}}
	var out []app.FileMatch
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(string(id))+"/complete/files", q.Encode(), nil, &out)
	return out, err
}

func (c *Client) ListCommands(ctx context.Context, id domain.SessionID) ([]app.Command, error) {
	var out []app.Command
	err := c.doJSON(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(string(id))+"/commands", "", nil, &out)
	return out, err
}

func (c *Client) ListQuotas(ctx context.Context) ([]domain.QuotaSnapshot, error) {
	var out []domain.QuotaSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/api/quotas", "", nil, &out)
	return out, err
}

func (c *Client) SetSubscribedSession(id domain.SessionID) { c.transport.SetSubscribedSession(id) }
func (c *Client) Events() <-chan remoteclient.StreamEvent  { return c.transport.Events() }
func (c *Client) Status() remoteclient.TransportStatus     { return c.transport.Status() }
func (c *Client) SetTransportMode(ctx context.Context, mode remoteclient.TransportMode) error {
	return c.transport.SetTransportMode(ctx, mode)
}
func (c *Client) Reconnect(ctx context.Context) error { return c.transport.Reconnect(ctx) }
func (c *Client) Close() error                        { return c.transport.Close() }

var _ remoteclient.Backend = (*Client)(nil)
