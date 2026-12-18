// Package jsonrpc implements a bidirectional NDJSON JSON-RPC 2.0 peer over streams.
package jsonrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

func NewError(code int, message string, data any) *Error {
	return &Error{Code: code, Message: message, Data: data}
}

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Handler func(ctx context.Context, req Request) (any, error)

type Peer struct {
	r       io.Reader
	w       io.Writer
	handler Handler
	onLog   func(string)

	writeMu   sync.Mutex
	pendMu    sync.Mutex
	pending   map[string]chan Response
	nextID    atomic.Int64
	wg        sync.WaitGroup
	done      chan struct{}
	closeOnce sync.Once
}

func NewPeer(r io.Reader, w io.Writer, handler Handler) *Peer {
	return &Peer{
		r:       r,
		w:       w,
		handler: handler,
		pending: map[string]chan Response{},
		done:    make(chan struct{}),
	}
}

func (p *Peer) WithLogger(log func(string)) *Peer {
	p.onLog = log
	return p
}

// Serve reads NDJSON frames from r until EOF or ctx cancellation.
func (p *Peer) Serve(ctx context.Context) error {
	serveCtx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		p.closeOnce.Do(func() { close(p.done) })
		p.wg.Wait()
	}()
	reader := bufio.NewReaderSize(p.r, 64<<10)
	type readResult struct {
		line []byte
		err  error
	}
	lines := make(chan readResult, 1)
	go func() {
		for {
			line, err := readLineUnbounded(reader)
			select {
			case lines <- readResult{line: line, err: err}:
			case <-serveCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-serveCtx.Done():
			return serveCtx.Err()
		case res := <-lines:
			if len(res.line) > 0 {
				trimmed := bytes.TrimSpace(res.line)
				if len(trimmed) > 0 {
					p.dispatchLine(serveCtx, trimmed)
				}
			}
			if res.err != nil {
				if errors.Is(res.err, io.EOF) {
					return nil
				}
				return res.err
			}
		}
	}
}

func readLineUnbounded(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		buf = append(buf, frag...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
	}
}

func (p *Peer) dispatchLine(ctx context.Context, raw []byte) {
	var msg struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   *Error          `json:"error"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		_ = p.writeFrame(Response{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &Error{Code: CodeParseError, Message: "invalid JSON"},
		})
		return
	}

	// Response to a server->client request.
	if msg.Method == "" && len(msg.ID) > 0 {
		key := canonicalID(msg.ID)
		p.pendMu.Lock()
		ch := p.pending[key]
		if ch != nil {
			delete(p.pending, key)
		}
		p.pendMu.Unlock()
		if ch != nil {
			ch <- Response{JSONRPC: "2.0", ID: msg.ID, Result: msg.Result, Error: msg.Error}
			close(ch)
		}
		return
	}

	if msg.JSONRPC != "2.0" || msg.Method == "" {
		id := msg.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		_ = p.writeFrame(Response{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		})
		return
	}

	req := Request{
		JSONRPC: msg.JSONRPC,
		ID:      append(json.RawMessage(nil), msg.ID...),
		Method:  msg.Method,
		Params:  append(json.RawMessage(nil), msg.Params...),
	}
	p.wg.Go(func() {
		p.handleRequest(ctx, req)
	})
}

func (p *Peer) handleRequest(ctx context.Context, req Request) {
	isNotification := len(bytes.TrimSpace(req.ID)) == 0
	if p.handler == nil {
		if !isNotification {
			_ = p.writeFrame(Response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &Error{Code: CodeMethodNotFound, Message: "method not found"},
			})
		}
		return
	}
	res, err := p.handler(ctx, req)
	if isNotification {
		return
	}
	if err != nil {
		var rpcErr *Error
		if !errors.As(err, &rpcErr) {
			rpcErr = &Error{Code: CodeInternalError, Message: err.Error()}
		}
		_ = p.writeFrame(Response{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	_ = p.writeFrame(Response{JSONRPC: "2.0", ID: req.ID, Result: res})
}

func (p *Peer) Notify(method string, params any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	return p.writeFrame(Request{JSONRPC: "2.0", Method: method, Params: rawParams})
}

func (p *Peer) Call(ctx context.Context, method string, params any, out any) error {
	idNum := p.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", idNum))
	key := canonicalID(idRaw)

	ch := make(chan Response, 1)
	p.pendMu.Lock()
	p.pending[key] = ch
	p.pendMu.Unlock()

	cleanup := func() {
		p.pendMu.Lock()
		delete(p.pending, key)
		p.pendMu.Unlock()
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			cleanup()
			return err
		}
		rawParams = b
	}
	if err := p.writeFrame(Request{JSONRPC: "2.0", ID: idRaw, Method: method, Params: rawParams}); err != nil {
		cleanup()
		return err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil {
			if raw, ok := resp.Result.(json.RawMessage); ok && len(raw) > 0 {
				return json.Unmarshal(raw, out)
			}
		}
		return nil
	case <-p.done:
		cleanup()
		return io.EOF
	case <-ctx.Done():
		cleanup()
		return ctx.Err()
	}
}

func (p *Peer) writeFrame(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = p.w.Write(b)
	return err
}

func canonicalID(id json.RawMessage) string {
	return strings.TrimSpace(string(id))
}

// DecodeStrict unmarshals params into dst, rejecting unknown fields.
func DecodeStrict(params json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &Error{Code: CodeInvalidParams, Message: err.Error()}
	}
	if dec.More() {
		return &Error{Code: CodeInvalidParams, Message: "unexpected trailing JSON"}
	}
	return nil
}
