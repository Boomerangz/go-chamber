package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexHTTP500Backoff(t *testing.T) {
	var calls int
	var slept []time.Duration
	var body, text string
	c := &Client{
		BaseURL: "https://example.com", Wire: Codex, Credentials: StaticCredentials{Token: "t", AccountID: "a"},
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			data, err := io.ReadAll(r.Body)
			if err != nil || len(data) == 0 || calls > 0 && body != string(data) {
				t.Fatal("retry changed request body")
			}
			body = string(data)
			calls++
			if calls < 3 {
				return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("private"))}, nil
			}
			const stream = `data: {"type":"response.output_text.delta","delta":"ok"}

data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}}

`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(stream))}, nil
		})},
		Sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			return nil
		},
	}
	res, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m"}, func(d domain.ModelDelta) error { text += d.Text; return nil })
	if err != nil || calls != 3 || text != "ok" || res.Message.Text != "ok" || len(slept) != 2 {
		t.Fatalf("calls=%d text=%q result=%+v slept=%v err=%v", calls, text, res, slept, err)
	}
	if slept[0] < 2*time.Second || slept[0] > 4*time.Second || slept[1] < 4*time.Second || slept[1] > 8*time.Second {
		t.Fatalf("expected 2–4s then 4–8s, got %v", slept)
	}
}

func TestGoalHTTP500RetriesUntilCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls, waits int
	c := &Client{
		BaseURL: "https://example.com", Wire: Responses,
		MaxAttempts: func(context.Context) int { return 1 },
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("private"))}, nil
		})},
		Sleep: func(ctx context.Context, d time.Duration) error {
			upper := []time.Duration{4, 8, 16, 30}[min(waits, 3)] * time.Second
			if d < upper/2 || d > upper {
				t.Fatalf("delay %d: %v", waits, d)
			}
			waits++
			if waits == 100 {
				cancel()
			}
			return ctx.Err()
		},
	}
	_, err := c.Stream(ctx, domain.ModelRequest{Model: "m", GoalActive: true}, nil)
	if !errors.Is(err, context.Canceled) || calls != 100 || waits != calls {
		t.Fatalf("calls=%d waits=%d err=%v", calls, waits, err)
	}
}

func TestGoalRetriesOnlyHTTP500BeyondLimit(t *testing.T) {
	for _, status := range []int{401, 503, 200} {
		calls := 0
		c := &Client{
			BaseURL: "https://example.com", Wire: Responses,
			HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if calls <= 5 {
					return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				stream := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream))}, nil
			})},
			Sleep: func(context.Context, time.Duration) error {
				if calls > 5 {
					t.Fatalf("retried status %d beyond limit", status)
				}
				return nil
			},
		}
		_, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, nil)
		if err == nil || calls != 6 {
			t.Fatalf("status=%d calls=%d err=%v", status, calls, err)
		}
	}
}

func TestHTTP500RetryLimits(t *testing.T) {
	for _, limit := range []int{1, 3, 5} {
		var calls, waits int
		var total time.Duration
		c := &Client{
			BaseURL: "https://example.com", Wire: Responses,
			MaxAttempts: func(context.Context) int { return limit },
			HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("private"))}, nil
			})},
			Sleep: func(_ context.Context, d time.Duration) error {
				upper := min(4*time.Second<<waits, 16*time.Second)
				if d < upper/2 || d > upper {
					t.Errorf("delay %d: %v", waits, d)
				}
				waits++
				total += d
				return nil
			},
		}
		_, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m"}, nil)
		if err == nil || err.Error() != "model endpoint returned HTTP 500" || calls < min(4, limit) || calls > limit || waits != calls-1 || total > 30*time.Second {
			t.Fatalf("limit=%d calls=%d waits=%d total=%v err=%v", limit, calls, waits, total, err)
		}
	}
}

func TestStreamRetryPoliciesAndRetryAfter(t *testing.T) {
	t.Run("429 retry-after succeeds on second attempt", func(t *testing.T) {
		var calls int
		var slept []time.Duration
		c := &Client{
			BaseURL: "https://example.com/v1",
			Wire:    Responses,
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					h := make(http.Header)
					h.Set("Retry-After", "2")
					return &http.Response{
						StatusCode: 429,
						Header:     h,
						Body:       io.NopCloser(strings.NewReader("rate limited")),
					}, nil
				}
				h := make(http.Header)
				h.Set("Content-Type", "text/event-stream")
				return &http.Response{
					StatusCode: 200,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}],\"usage\":{\"input_tokens\":3}}}\n\n")),
				}, nil
			})},
			Sleep: func(_ context.Context, d time.Duration) error {
				slept = append(slept, d)
				return nil
			},
		}
		res, err := c.Stream(context.Background(), domain.ModelRequest{Model: "m"}, nil)
		if err != nil || calls != 2 || len(slept) != 1 || slept[0] != 2*time.Second || res.Usage.Input != 3 {
			t.Fatalf("res=%+v calls=%d slept=%v err=%v", res, calls, slept, err)
		}
	})

	t.Run("retry-after above 30s cap fails immediately", func(t *testing.T) {
		var calls int
		c := &Client{
			BaseURL: "https://example.com/v1",
			Wire:    Responses,
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				h := make(http.Header)
				h.Set("Retry-After", "120")
				return &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
			})},
			Sleep: func(context.Context, time.Duration) error { t.Fatal("should not sleep"); return nil },
		}
		_, err := c.Stream(context.Background(), domain.ModelRequest{Model: "m"}, nil)
		if err == nil || calls != 1 {
			t.Fatalf("expected 1 call and error, got calls=%d err=%v", calls, err)
		}
	})

	t.Run("wrong content-type on 200 is not retried", func(t *testing.T) {
		var calls int
		c := &Client{
			BaseURL: "https://example.com/v1",
			Wire:    Responses,
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				h := make(http.Header)
				h.Set("Content-Type", "application/json")
				return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})},
			Sleep: func(context.Context, time.Duration) error { return nil },
		}
		_, err := c.Stream(context.Background(), domain.ModelRequest{Model: "m"}, nil)
		if err == nil || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})

	t.Run("transport error before write retries; cancel during sleep stops", func(t *testing.T) {
		var calls int
		c := &Client{
			BaseURL: "https://example.com/v1",
			Wire:    Responses,
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("dial tcp: connection refused")
			})},
			Sleep: func(context.Context, time.Duration) error {
				return context.Canceled
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := c.Stream(ctx, domain.ModelRequest{Model: "m"}, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}
