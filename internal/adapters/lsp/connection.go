package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

const (
	stderrTailLimit   = 64 << 10
	cancelGracePeriod = 2 * time.Second
)

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	result json.RawMessage
	err    error
}

type ringTail struct {
	mu      sync.Mutex
	buf     []byte
	secrets []string
}

func (r *ringTail) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > stderrTailLimit {
		r.buf = append([]byte(nil), r.buf[len(r.buf)-stderrTailLimit:]...)
	}
	return len(p), nil
}

func (r *ringTail) String() string {
	r.mu.Lock()
	s := strings.TrimSpace(string(r.buf))
	secrets := r.secrets
	r.mu.Unlock()
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "***")
		}
	}
	return s
}

type connection struct {
	writeMu sync.Mutex
	stdin   io.WriteCloser
	stdout  io.ReadCloser

	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan rpcResponse
	dead    bool
	deadErr error

	onFatal func(error)
	done    chan struct{}
}

func newConnection(stdin io.WriteCloser, stdout io.ReadCloser, onFatal func(error)) *connection {
	c := &connection{
		stdin:   stdin,
		stdout:  stdout,
		pending: map[int64]chan rpcResponse{},
		onFatal: onFatal,
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *connection) isDead() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dead
}

func (c *connection) failAll(err error) {
	c.mu.Lock()
	if c.dead {
		c.mu.Unlock()
		return
	}
	c.dead = true
	c.deadErr = err
	pending := c.pending
	c.pending = map[int64]chan rpcResponse{}
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- rpcResponse{err: err}
	}
	if c.onFatal != nil {
		c.onFatal(err)
	}
}

func (c *connection) writeRaw(msg any) error {
	c.writeMu.Lock()
	err := writeMessage(c.stdin, msg)
	c.writeMu.Unlock()
	if err != nil {
		lerr := &app.LspError{Code: app.LspErrServerExited, Message: fmt.Sprintf("write to LSP stdin failed: %v", err)}
		c.failAll(lerr)
		return lerr
	}
	return nil
}

func (c *connection) notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return c.writeRaw(msg)
}

func (c *connection) call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.mu.Lock()
	if c.dead {
		err := c.deadErr
		c.mu.Unlock()
		return nil, err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := c.writeRaw(req); err != nil {
		return nil, err
	}

	var deadline <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		deadline = t.C
	}

	select {
	case resp := <-ch:
		return resp.result, resp.err
	case <-deadline:
		_ = c.notify("$/cancelRequest", map[string]any{"id": id})
		grace := time.NewTimer(cancelGracePeriod)
		defer grace.Stop()
		select {
		case <-ch:
		case <-grace.C:
			c.failAll(&app.LspError{Code: app.LspErrTimeout, Message: fmt.Sprintf("LSP %s timed out after %s", method, timeout)})
		}
		c.dropPending(id)
		return nil, &app.LspError{Code: app.LspErrTimeout, Message: fmt.Sprintf("LSP %s timed out after %s", method, timeout)}
	case <-ctx.Done():
		_ = c.notify("$/cancelRequest", map[string]any{"id": id})
		grace := time.NewTimer(cancelGracePeriod)
		defer grace.Stop()
		select {
		case <-ch:
		case <-grace.C:
			c.failAll(ctx.Err())
		}
		c.dropPending(id)
		return nil, ctx.Err()
	}
}

func (c *connection) dropPending(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *connection) readLoop() {
	defer close(c.done)
	reader := bufio.NewReaderSize(c.stdout, 64<<10)
	for {
		raw, err := readMessage(reader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.failAll(&app.LspError{Code: app.LspErrServerExited, Message: "LSP server closed stdout"})
				return
			}
			c.failAll(err)
			return
		}
		var env rpcEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			c.failAll(&app.LspError{Code: app.LspErrProtocolError, Message: fmt.Sprintf("decode LSP envelope: %v", err)})
			return
		}
		// Server -> client request (has both method and id)
		if env.Method != "" && len(env.ID) > 0 && string(env.ID) != "null" {
			go c.handleServerRequest(env)
			continue
		}
		// Server -> client notification (method without id): ignore
		if env.Method != "" {
			continue
		}
		// Response to our outgoing request
		if len(env.ID) > 0 && string(env.ID) != "null" {
			var id int64
			if err := json.Unmarshal(env.ID, &id); err != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch == nil {
				continue
			}
			if env.Error != nil {
				ch <- rpcResponse{err: &app.LspError{
					Code:    app.LspErrServerError,
					Message: fmt.Sprintf("server error %d: %s", env.Error.Code, env.Error.Message),
				}}
			} else {
				ch <- rpcResponse{result: env.Result}
			}
		}
	}
}

func (c *connection) handleServerRequest(env rpcEnvelope) {
	switch env.Method {
	case "workspace/configuration":
		var params struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(env.Params, &params)
		res := make([]any, len(params.Items))
		_ = c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": env.ID, "result": res})
	case "window/workDoneProgress/create", "client/registerCapability", "client/unregisterCapability":
		_ = c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": env.ID, "result": nil})
	default:
		_ = c.writeRaw(map[string]any{
			"jsonrpc": "2.0",
			"id":      env.ID,
			"error":   map[string]any{"code": -32601, "message": "method not supported by read-only go-chamber LSP client"},
		})
	}
}
