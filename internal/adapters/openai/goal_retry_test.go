package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const completeResponse = `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":7}}}

`

func retryResponse(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(body)}
}

func TestGoalTransientFailuresShareBackoff(t *testing.T) {
	statuses := []int{408, 429, 500, 502, 503, 504, 529}
	var calls, waits int
	c := &Client{BaseURL: "https://example.com", Wire: Responses, MaxAttempts: func(context.Context) int { return 1 }}
	c.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls <= len(statuses) {
			resp := retryResponse(statuses[calls-1], strings.NewReader("private"))
			if resp.StatusCode == 429 {
				resp.Header.Set("Retry-After", "60")
			}
			return resp, nil
		}
		switch calls - len(statuses) {
		case 1:
			return nil, syscall.ECONNREFUSED
		case 2, 3:
			httptrace.ContextClientTrace(r.Context()).WroteRequest(httptrace.WroteRequestInfo{})
			if calls == len(statuses)+2 {
				return nil, context.DeadlineExceeded
			}
			return nil, syscall.ECONNRESET
		case 4:
			return retryResponse(200, iotest.ErrReader(errors.New("private connection failure"))), nil
		case 5:
			return retryResponse(200, strings.NewReader("data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"old\",\"name\":\"write\",\"arguments\":\"{}\"}}\n\n")), nil
		}
		return retryResponse(200, strings.NewReader(completeResponse)), nil
	})}
	c.Sleep = func(_ context.Context, delay time.Duration) error {
		upper := []time.Duration{4, 8, 16, 30}[min(waits, 3)] * time.Second
		if waits == 1 {
			if delay != time.Minute {
				t.Fatalf("Retry-After ignored: %v", delay)
			}
		} else if delay < upper/2 || delay > upper {
			t.Fatalf("wait %d: %v", waits, delay)
		}
		waits++
		return nil
	}
	res, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, nil)
	if err != nil || calls != len(statuses)+6 || waits != calls-1 || res.Message.Text != "ok" || len(res.Message.ToolCalls) != 0 || res.Usage.Input != 7 {
		t.Fatalf("calls=%d waits=%d res=%+v err=%v", calls, waits, res, err)
	}
}

func TestGoalRetryDiscardsPartialChat(t *testing.T) {
	const partial = `data: {"choices":[{"delta":{"content":"discard","reasoning":"draft","tool_calls":[{"index":0,"id":"old","function":{"name":"write","arguments":"{}"}}]}}],"usage":{"prompt_tokens":5}}

`
	const done = `data: {"choices":[{"delta":{"content":"fresh"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7}}

data: [DONE]

`
	calls := 0
	c := &Client{BaseURL: "https://example.com", Wire: ChatCompletions, Sleep: func(context.Context, time.Duration) error { return nil }}
	c.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return retryResponse(200, strings.NewReader(partial)), nil
		}
		return retryResponse(200, strings.NewReader(done)), nil
	})}
	var text string
	var spent int64
	res, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, func(d domain.ModelDelta) error {
		if d.Retry != nil {
			spent += d.Retry.Input
			text = ""
		}
		text += d.Text + d.Reasoning
		return nil
	})
	if err != nil || calls != 2 || text != "fresh" || spent != 5 || res.Usage.Input != 7 || len(res.Message.ToolCalls) != 0 || strings.Contains(string(res.Message.Replay.Data), "discard") {
		t.Fatalf("calls=%d text=%q spent=%d res=%+v err=%v", calls, text, spent, res, err)
	}
}

func TestGoalRetriesOnlyExplicitTransientStreamErrors(t *testing.T) {
	for _, tc := range []struct {
		wire  Wire
		data  string
		retry bool
	}{
		{Responses, `{"type":"response.failed","response":{"error":{"code":"server_error"}}}`, true},
		{Responses, `{"type":"error","code":"timeout"}`, true},
		{Responses, `{"type":"error","error":{"code":"overloaded_error"}}`, true},
		{ChatCompletions, `{"error":{"code":503}}`, true},
		{ChatCompletions, `{"error":{"code":"rate_limit_exceeded"}}`, true},
		{Responses, `{"type":"response.failed","response":{"error":{"code":"invalid_request_error","message":"private server_error"}}}`, false},
		{ChatCompletions, `{"error":{"code":"insufficient_quota","message":"private timeout"}}`, false},
	} {
		calls := 0
		c := &Client{BaseURL: "https://example.com", Wire: tc.wire, Sleep: func(context.Context, time.Duration) error { return nil }}
		c.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return retryResponse(200, strings.NewReader("data: "+tc.data+"\n\n")), nil
			}
			return retryResponse(401, strings.NewReader("private")), nil
		})}
		_, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, nil)
		if err == nil || (calls == 2) != tc.retry || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: calls=%d err=%v", tc.data, calls, err)
		}
	}
}

func TestOrdinaryTruncatedStreamStillReturnsUnexpectedEOF(t *testing.T) {
	c := &Client{BaseURL: "https://example.com", Wire: Responses,
		Sleep: func(context.Context, time.Duration) error { t.Fatal("unexpected retry"); return nil },
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return retryResponse(200, strings.NewReader("data: {\"type\":\"response.created\"}\n\n")), nil
		})},
	}
	_, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m"}, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestGoalIdleTimeoutResetsOnProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		calls := 0
		c := &Client{BaseURL: "https://example.com", Wire: Responses, Sleep: func(context.Context, time.Duration) error { return nil }}
		c.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				select {
				case <-r.Context().Done():
					return nil, r.Context().Err()
				case <-time.After(6 * time.Minute):
					t.Fatal("no timeout waiting for headers")
				}
			case 2:
				pr, pw := io.Pipe()
				go func() {
					defer func() { _ = pw.Close() }()
					time.Sleep(4 * time.Minute)
					_, _ = io.WriteString(pw, "data: {\"type\":\"response.created\"}\n\n")
					select {
					case <-r.Context().Done():
					case <-time.After(6 * time.Minute):
						t.Error("stalled SSE not canceled")
					}
				}()
				return retryResponse(200, pr), nil
			}
			return retryResponse(200, strings.NewReader(completeResponse)), nil
		})}
		res, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, nil)
		if err != nil || calls != 3 || res.Message.Text != "ok" || time.Since(started) != 14*time.Minute {
			t.Fatalf("calls=%d elapsed=%s err=%v", calls, time.Since(started), err)
		}
	})
}

func TestGoalDoesNotRetryProtocolOrConsumerErrors(t *testing.T) {
	for _, stream := range []string{"data: {bad}\n\n", "data: " + strings.Repeat("x", maxEventBytes), "data: {\"type\":\"response.output_text.delta\",\"delta\":\"x\"}\n\n"} {
		c := &Client{BaseURL: "https://example.com", Wire: Responses,
			Sleep: func(context.Context, time.Duration) error { t.Fatal("unexpected retry"); return nil },
			HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return retryResponse(200, strings.NewReader(stream)), nil
			})},
		}
		_, err := c.Stream(t.Context(), domain.ModelRequest{Model: "m", GoalActive: true}, func(domain.ModelDelta) error { return io.ErrUnexpectedEOF })
		if err == nil {
			t.Fatal("expected error")
		}
	}
}
