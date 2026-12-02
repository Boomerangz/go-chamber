package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	// bodyReadTimeout bounds how long a request body may take to arrive,
	// so a client trickling one (slowloris) cannot hold a handler.
	bodyReadTimeout = time.Minute
	// responseWriteTimeout bounds a reply, except MCP's and WebSockets',
	// which are held open by design.
	responseWriteTimeout = 5 * time.Minute
)

const (
	// publicBodyLimit caps bodies of the OAuth endpoints anyone can reach.
	publicBodyLimit = 64 << 10
	// mcpBodyLimit caps one MCP message, read in part before auth.
	mcpBodyLimit = 4 << 20
)

// Bounded puts per-request deadlines and body caps on next. They are set
// per request with http.ResponseController rather than as server-wide
// ReadTimeout/WriteTimeout, which would cut MCP's long calls and event
// streams. The read deadline covers the body only and is lifted once it is
// in, so the connection's background read never meets it.
func Bounded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		if r.URL.Path != "/api/mcp" && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			_ = rc.SetWriteDeadline(time.Now().Add(responseWriteTimeout))
		}
		if limit := bodyLimit(r.URL.Path); limit > 0 && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
			if rc.SetReadDeadline(time.Now().Add(bodyReadTimeout)) == nil {
				r.Body = &liftOnEOF{ReadCloser: r.Body, rc: rc}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func bodyLimit(path string) int64 {
	switch {
	case path == "/api/mcp":
		return mcpBodyLimit
	case strings.HasPrefix(path, "/oauth/"), strings.HasPrefix(path, "/.well-known/"):
		return publicBodyLimit
	}
	return 0
}

// liftOnEOF lifts the body's read deadline once the body is in.
type liftOnEOF struct {
	io.ReadCloser
	rc   *http.ResponseController
	once sync.Once
}

func (b *liftOnEOF) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.once.Do(func() { _ = b.rc.SetReadDeadline(time.Time{}) })
	}
	return n, err
}
