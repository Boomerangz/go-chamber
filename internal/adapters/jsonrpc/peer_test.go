package jsonrpc

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPeerBidirectionalRequestsAndLargeLines(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var server *Peer
	server = NewPeer(c2sR, s2cW, func(ctx context.Context, req Request) (any, error) {
		switch req.Method {
		case "echo":
			var in struct {
				Text string `json:"text"`
			}
			if err := DecodeStrict(req.Params, &in); err != nil {
				return nil, err
			}
			return map[string]string{"text": in.Text}, nil
		case "ask":
			var reply struct {
				OK bool `json:"ok"`
			}
			if err := server.Call(ctx, "client/confirm", map[string]string{"q": "sure?"}, &reply); err != nil {
				return nil, err
			}
			return reply, nil
		default:
			return nil, &Error{Code: CodeMethodNotFound, Message: "unknown method"}
		}
	})

	client := NewPeer(s2cR, c2sW, func(_ context.Context, req Request) (any, error) {
		if req.Method == "client/confirm" {
			return map[string]bool{"ok": true}, nil
		}
		return nil, &Error{Code: CodeMethodNotFound, Message: "nope"}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() { _ = server.Serve(ctx) }()
	go func() { _ = client.Serve(ctx) }()

	// Large payload (> 64 KiB scanner default).
	big := strings.Repeat("a", 128<<10)
	var echoOut struct {
		Text string `json:"text"`
	}
	if err := client.Call(ctx, "echo", map[string]string{"text": big}, &echoOut); err != nil || echoOut.Text != big {
		t.Fatalf("large echo failed: len=%d err=%v", len(echoOut.Text), err)
	}

	// Server->client call nested inside client->server call.
	var askOut struct {
		OK bool `json:"ok"`
	}
	if err := client.Call(ctx, "ask", map[string]any{}, &askOut); err != nil || !askOut.OK {
		t.Fatalf("bidirectional call failed: %+v err=%v", askOut, err)
	}

	// Unknown field rejected by DecodeStrict.
	var dummy json.RawMessage
	err := client.Call(ctx, "echo", map[string]any{"text": "hi", "extra": 1}, &dummy)
	if err == nil || !strings.Contains(err.Error(), "-32602") {
		t.Fatalf("expected -32602 invalid params, got %v", err)
	}

	_ = c2sW.Close()
	_ = s2cW.Close()
}


func TestPeerEOFUnblocksPendingCallAndProtocolErrors(t *testing.T) {
	// Test invalid JSON and invalid request frames + nil handler.
	var out strings.Builder
	in := strings.NewReader("not-json\n{\"jsonrpc\":\"1.0\",\"id\":1,\"method\":\"x\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"x\"}\n")
	p := NewPeer(in, &out, nil).WithLogger(func(string) {})
	if err := p.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "-32700") || !strings.Contains(got, "-32600") || !strings.Contains(got, "-32601") {
		t.Fatalf("unexpected error responses: %s", got)
	}

	// Test EOF unblocks an in-flight Call inside a handler without deadlocking Serve.
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	var srv *Peer
	started := make(chan struct{})
	srv = NewPeer(c2sR, s2cW, func(ctx context.Context, req Request) (any, error) {
		close(started)
		return nil, srv.Call(ctx, "never-answered", nil, nil)
	})
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(context.Background()) }()
	go func() { _, _ = io.Copy(io.Discard, s2cR) }()

	_, _ = io.WriteString(c2sW, `{"jsonrpc":"2.0","id":1,"method":"block"}`+"\n")
	<-started
	_ = c2sW.Close()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve EOF err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve deadlocked on EOF with in-flight Call")
	}
	_ = s2cW.Close()

	// DecodeStrict edge cases.
	var dst struct {
		A int `json:"a"`
	}
	if err := DecodeStrict(nil, &dst); err != nil {
		t.Fatalf("DecodeStrict empty: %v", err)
	}
	if err := DecodeStrict(json.RawMessage(`{"a":1} {"a":2}`), &dst); err == nil {
		t.Fatalf("expected trailing JSON error")
	}
}
