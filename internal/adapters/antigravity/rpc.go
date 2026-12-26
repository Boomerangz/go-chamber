package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("acp error %d: %s", e.Code, e.Message)
}

type rpcFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcReply struct {
	result json.RawMessage
	err    *rpcError
}

// acpConn is an ordered NDJSON JSON-RPC 2.0 client transport for `agy acp`:
// notifications (`session/update`) run synchronously in wire order so every
// delta arrives in order and completes before a `session/prompt` response wakes
// its caller, while blocking server requests (`session/request_permission`) run
// in tracked goroutines.
type acpConn struct {
	r         io.Reader
	w         io.Writer
	onNotify  func(method string, params json.RawMessage)
	onRequest func(ctx context.Context, id json.RawMessage, method string, params json.RawMessage) (any, error)

	writeMu   sync.Mutex
	pendMu    sync.Mutex
	pending   map[string]chan rpcReply
	nextID    atomic.Int64
	wg        sync.WaitGroup
	done      chan struct{}
	closeOnce sync.Once
}

func newACPConn(
	r io.Reader,
	w io.Writer,
	onNotify func(method string, params json.RawMessage),
	onRequest func(ctx context.Context, id json.RawMessage, method string, params json.RawMessage) (any, error),
) *acpConn {
	return &acpConn{
		r:         r,
		w:         w,
		onNotify:  onNotify,
		onRequest: onRequest,
		pending:   map[string]chan rpcReply{},
		done:      make(chan struct{}),
	}
}

func (c *acpConn) Serve(ctx context.Context) error {
	serveCtx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		c.closeOnce.Do(func() { close(c.done) })
		c.wg.Wait()
	}()

	reader := bufio.NewReaderSize(c.r, 64<<10)
	for {
		line, err := readBoundedLine(reader)
		if len(line) > 0 {
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				c.dispatch(serveCtx, trimmed)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

const maxACPFrameBytes = 64 << 20

func readBoundedLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxACPFrameBytes {
			return nil, fmt.Errorf("antigravity: ACP frame exceeds %d bytes", maxACPFrameBytes)
		}
		buf = append(buf, frag...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return buf, err
		}
	}
}

func (c *acpConn) dispatch(ctx context.Context, raw []byte) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return
	}

	// Response to our client->server Call.
	if msg.Method == "" && hasRPCID(msg.ID) {
		key := canonicalRPCID(msg.ID)
		c.pendMu.Lock()
		ch := c.pending[key]
		if ch != nil {
			delete(c.pending, key)
		}
		c.pendMu.Unlock()
		if ch != nil {
			ch <- rpcReply{result: msg.Result, err: msg.Error}
			close(ch)
		}
		return
	}

	if msg.Method == "" {
		return
	}

	// Notification (no ID, or `"id": null`): process synchronously in exact wire order!
	if !hasRPCID(msg.ID) {
		if c.onNotify != nil {
			c.onNotify(msg.Method, msg.Params)
		}
		return
	}

	// Server->client request (e.g. session/request_permission): run concurrently.
	idCopy := append(json.RawMessage(nil), msg.ID...)
	paramsCopy := append(json.RawMessage(nil), msg.Params...)
	method := msg.Method
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		if c.onRequest == nil {
			_ = c.writeFrame(rpcFrame{
				JSONRPC: "2.0",
				ID:      idCopy,
				Error:   &rpcError{Code: -32601, Message: "method not found"},
			})
			return
		}
		res, err := c.onRequest(ctx, idCopy, method, paramsCopy)
		if err != nil {
			_ = c.writeFrame(rpcFrame{
				JSONRPC: "2.0",
				ID:      idCopy,
				Error:   &rpcError{Code: -32603, Message: err.Error()},
			})
			return
		}
		_ = c.writeFrame(rpcFrame{JSONRPC: "2.0", ID: idCopy, Result: res})
	}()
}

func (c *acpConn) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.writeFrame(rpcFrame{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *acpConn) Call(ctx context.Context, method string, params any, out any) error {
	idNum := c.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", idNum))
	key := canonicalRPCID(idRaw)

	ch := make(chan rpcReply, 1)
	c.pendMu.Lock()
	c.pending[key] = ch
	c.pendMu.Unlock()

	cleanup := func() {
		c.pendMu.Lock()
		delete(c.pending, key)
		c.pendMu.Unlock()
	}

	raw, err := json.Marshal(params)
	if err != nil {
		cleanup()
		return err
	}
	if err := c.writeFrame(rpcFrame{JSONRPC: "2.0", ID: idRaw, Method: method, Params: raw}); err != nil {
		cleanup()
		return err
	}

	select {
	case rep := <-ch:
		if rep.err != nil {
			return rep.err
		}
		if out != nil && len(rep.result) > 0 {
			return json.Unmarshal(rep.result, out)
		}
		return nil
	case <-c.done:
		cleanup()
		return io.EOF
	case <-ctx.Done():
		cleanup()
		return ctx.Err()
	}
}

func (c *acpConn) writeFrame(v rpcFrame) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(b)
	return err
}
