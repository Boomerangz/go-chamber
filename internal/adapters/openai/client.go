// Package openai implements model inference over OpenAI-compatible HTTP/SSE.
package openai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type Wire string

const (
	ChatCompletions Wire = "chat-completions"
	Responses       Wire = "responses"
	Codex           Wire = "codex-responses"
	OpenRouter      Wire = "openrouter"
)

// CredentialSource resolves or refreshes authorization without exposing it to
// the model context, UI events, or diagnostics.
type CredentialSource interface {
	Credential(context.Context) (StaticCredentials, error)
}

type StaticCredentials struct {
	Token     string
	AccountID string
}

func (s StaticCredentials) Credential(context.Context) (StaticCredentials, error) { return s, nil }

type Client struct {
	// CatalogClientVersion overrides the tested Codex catalog compatibility version.
	CatalogClientVersion string
	// CodexCLIVersion optionally supplies the installed Codex release version.
	CodexCLIVersion func(context.Context) string
	// CodexReleaseVersion optionally supplies the latest published stable version.
	CodexReleaseVersion func(context.Context) string
	BaseURL             string
	Wire                Wire
	Credentials         CredentialSource
	Gateway             *CodexGatewayStore
	HTTP                *http.Client
	MaxAttempts         func(context.Context) int
	Sleep               func(context.Context, time.Duration) error
	Now                 func() time.Time
}

var _ app.ModelClient = (*Client)(nil)

const codexTurnHeader = "X-Codex-Turn-State"

type codexTurnKey struct{ client *Client }

type codexTurnState struct {
	session domain.SessionID
	source  string
	value   string
}

// WithModelTurn keeps the first routing token for this turn only. The client
// itself is shared by sessions, and the token must never enter saved history.
func (c *Client) WithModelTurn(ctx context.Context) context.Context {
	if c.Wire != Codex {
		return ctx
	}
	return context.WithValue(ctx, codexTurnKey{c}, new(atomic.Pointer[codexTurnState]))
}

// HTTPError intentionally excludes response bodies: an upstream may echo secrets.
type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("model endpoint returned HTTP %d", e.Status) }

func (c *Client) Stream(ctx context.Context, in domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	result, err := c.stream(ctx, in, emit)
	if err != nil {
		return domain.ModelResult{Usage: result.Usage}, err
	}
	return result, nil
}

func (c *Client) stream(ctx context.Context, in domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	var zero domain.ModelResult
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	endpoint, proxyToken, err := c.modelEndpoint()
	if err != nil {
		return zero, err
	}
	if in.Model == "" {
		return zero, errors.New("model is required")
	}
	var auth StaticCredentials
	if c.Credentials != nil {
		auth, err = c.Credentials.Credential(ctx)
		if err != nil {
			return zero, err
		}
	}
	if c.Wire == Codex && (auth.Token == "" || auth.AccountID == "") {
		return zero, errors.New("codex subscription login required")
	}
	if c.Wire == OpenRouter && auth.Token == "" {
		return zero, errors.New("openrouter API key required")
	}
	identity := auth.AccountID
	if identity == "" {
		identity = auth.Token
	}
	source := fmt.Sprintf("%x", sha256.Sum256([]byte(string(c.Wire)+"\x00"+endpoint+"\x00"+in.Model+"\x00"+identity)))
	body, err := c.requestBody(in, source)
	if err != nil {
		return zero, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return zero, errors.New("invalid model request")
	}
	client := http.Client{}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	// Neither OAuth nor inference credentials follow redirects to another endpoint.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	maxAttempts := 3
	if c.MaxAttempts != nil {
		maxAttempts = min(5, max(1, c.MaxAttempts(ctx)))
	}
	sleepFn := c.Sleep
	if sleepFn == nil {
		sleepFn = waitContext
	}
	nowFn := c.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	const (
		retryBaseDelay = 500 * time.Millisecond
		retryMaxDelay  = 8 * time.Second
		retryMaxTotal  = 30 * time.Second
	)
	var totalSlept time.Duration
	var goalRetryAfter time.Duration
	turn, _ := ctx.Value(codexTurnKey{c}).(*atomic.Pointer[codexTurnState])

	for attempt := 1; ; attempt++ {
		if in.GoalActive && attempt > 1 && ctx.Err() == nil {
			delay := equalJitterDelay(4*time.Second, 30*time.Second, min(attempt-1, 4))
			if err := sleepFn(ctx, max(delay, goalRetryAfter)); err != nil {
				return zero, err
			}
			goalRetryAfter = 0
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		var wrote atomic.Bool
		trace := &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
		}
		reqCtx := httptrace.WithClientTrace(ctx, trace)
		r, rerr := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
		if rerr != nil {
			return zero, errors.New("invalid model endpoint")
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/event-stream")
		if proxyToken != "" {
			r.Header.Set(codexGatewayHeader, proxyToken)
		}
		if auth.Token != "" {
			r.Header.Set("Authorization", "Bearer "+auth.Token)
		}
		if c.Wire == Codex {
			r.Header.Set("ChatGPT-Account-ID", auth.AccountID)
			r.Header.Set("OpenAI-Beta", "responses=experimental")
			r.Header.Set("originator", "go-chamber")
			if in.SessionID != "" {
				r.Header.Set("Session-Id", string(in.SessionID))
				if turn != nil {
					if state := turn.Load(); state != nil && state.session == in.SessionID && state.source == source {
						r.Header.Set(codexTurnHeader, state.value)
					}
				}
			}
		}

		var resp *http.Response
		var derr error
		if in.GoalActive {
			resp, derr = doGoalRequest(&client, r)
		} else {
			resp, derr = client.Do(r)
		}
		if derr != nil {
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			if in.GoalActive && transientTransport(derr) {
				continue
			}
			if !in.GoalActive && !wrote.Load() && attempt < maxAttempts {
				delay := equalJitterDelay(retryBaseDelay, retryMaxDelay, attempt)
				if totalSlept+delay <= retryMaxTotal {
					if serr := sleepFn(ctx, delay); serr != nil {
						return zero, ctx.Err()
					}
					totalSlept += delay
					continue
				}
			}
			return zero, errors.New("model request transport failed")
		}

		if resp.StatusCode != http.StatusOK {
			retryAfterHeader := resp.Header.Get("Retry-After")
			status := resp.StatusCode
			_ = resp.Body.Close()
			if in.GoalActive && isRetryableStatus(status) {
				goalRetryAfter, _ = retryAfterDelay(status, retryAfterHeader, nowFn())
				continue
			}
			httpErr := &HTTPError{Status: status}
			if isRetryableStatus(status) && attempt < maxAttempts {
				delay, overCap := retryDelay(status, retryAfterHeader, nowFn(), retryBaseDelay, retryMaxDelay, retryMaxTotal, attempt)
				if overCap || totalSlept+delay > retryMaxTotal {
					return zero, httpErr
				}
				if delay > 0 {
					if serr := sleepFn(ctx, delay); serr != nil {
						return zero, ctx.Err()
					}
					totalSlept += delay
				}
				continue
			}
			return zero, httpErr
		}

		contentType := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(contentType, "text/event-stream") && (c.Wire != Codex || contentType != "") {
			_ = resp.Body.Close()
			return zero, errors.New("model endpoint did not return SSE")
		}
		if c.Wire == Codex && turn != nil && in.SessionID != "" {
			if value := resp.Header.Get(codexTurnHeader); value != "" {
				turn.CompareAndSwap(nil, &codexTurnState{session: in.SessionID, source: source, value: value})
			}
		}
		if emit == nil {
			emit = func(domain.ModelDelta) error { return nil }
		}
		var res domain.ModelResult
		var serr error
		if c.chat() {
			res, serr = readChat(ctx, resp.Body, source, emit)
		} else {
			res, serr = readResponses(ctx, resp.Body, source, c.Wire == Codex, emit)
		}
		_ = resp.Body.Close()
		if in.GoalActive && (errors.Is(serr, errSSERead) || errors.Is(serr, errSSETruncated) || errors.Is(serr, errSSETransient)) {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if err := emit(domain.ModelDelta{Retry: &res.Usage}); err != nil {
				return res, err
			}
			continue
		}
		return res, serr
	}
}

func isRetryableStatus(status int) bool {
	switch status {
	case 408, 429, 500, 502, 503, 504, 529:
		return true
	default:
		return false
	}
}

func equalJitterDelay(base, maxDelay time.Duration, attempt int) time.Duration {
	d := base << (attempt - 1)
	if d > maxDelay || d <= 0 {
		d = maxDelay
	}
	half := d / 2
	if half <= 0 {
		return d
	}
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

func retryDelay(status int, retryAfter string, now time.Time, base, maxDelay, maxTotal time.Duration, attempt int) (time.Duration, bool) {
	if status == http.StatusInternalServerError {
		return equalJitterDelay(4*time.Second, 16*time.Second, attempt), false
	}
	if d, ok := retryAfterDelay(status, retryAfter, now); ok {
		return d, d > maxTotal
	}
	return equalJitterDelay(base, maxDelay, attempt), false
}

func retryAfterDelay(status int, header string, now time.Time) (time.Duration, bool) {
	if status != 429 && status != 503 {
		return 0, false
	}
	raw := strings.TrimSpace(header)
	if secs, err := strconv.ParseUint(raw, 10, 63); err == nil {
		return time.Duration(min(secs, uint64((1<<63-1)/time.Second))) * time.Second, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		return max(0, t.Sub(now)), true
	}
	return 0, false
}

func (c *Client) modelEndpoint() (string, string, error) {
	if c.Wire == Codex && c.Gateway != nil {
		gateway, err := c.Gateway.load()
		if err != nil {
			return "", "", err
		}
		if gateway.BaseURL != "" {
			return gateway.BaseURL + "/responses", gateway.Token, nil
		}
	}
	endpoint, err := c.endpoint()
	return endpoint, "", err
}

func (c *Client) endpoint() (string, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" && c.Wire == OpenRouter {
		base = "https://openrouter.ai/api/v1"
	}
	if base == "" && c.Wire == Codex {
		base = "https://chatgpt.com/backend-api"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid model base URL")
	}
	switch c.Wire {
	case Codex:
		if strings.HasSuffix(base, "/codex/responses") {
			return base, nil
		}
		if strings.HasSuffix(base, "/codex") {
			return base + "/responses", nil
		}
		return base + "/codex/responses", nil
	case Responses:
		return base + "/responses", nil
	case ChatCompletions, OpenRouter:
		return base + "/chat/completions", nil
	default:
		return "", errors.New("unsupported model wire protocol")
	}
}

func (c *Client) chat() bool { return c.Wire == ChatCompletions || c.Wire == OpenRouter }
