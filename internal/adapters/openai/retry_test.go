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
