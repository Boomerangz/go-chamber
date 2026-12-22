package openai

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

const goalIdleTimeout = 5 * time.Minute

func transientTransport(err error) bool {
	var op *net.OpError
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout() || errors.As(err, &op) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE)
}

func doGoalRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(goalIdleTimeout, func() { cancel(context.DeadlineExceeded) })
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		timer.Stop()
		cancel(err)
		return nil, context.Cause(ctx)
	}
	timer.Reset(goalIdleTimeout)
	resp.Body = &goalBody{ReadCloser: resp.Body, timer: timer, cancel: cancel}
	return resp, nil
}

type goalBody struct {
	io.ReadCloser
	timer  *time.Timer
	cancel context.CancelCauseFunc
}

func (b *goalBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(goalIdleTimeout)
	}
	return n, err
}

func (b *goalBody) Close() error {
	b.timer.Stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}
