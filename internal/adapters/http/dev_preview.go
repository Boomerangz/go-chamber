package httpapi

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const maxDevPreviewHTMLBytes = 4 << 20

var (
	errLoopbackOnly                             = errors.New("dev preview proxy allows loopback targets only")
	sharedLoopbackProxyClient http.RoundTripper = &http.Transport{
		DialContext:           loopbackDialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
	}
)

type compositeReadCloser struct {
	io.Reader
	io.Closer
}

type DevPreview interface {
	Set(context.Context, domain.SessionID, app.DevPreviewInput) (app.DevPreviewTarget, error)
	Get(context.Context, domain.SessionID) (*app.DevPreviewTarget, error)
	Lookup(targetID string) (app.DevPreviewTarget, bool)
	Delete(context.Context, domain.SessionID) error
}

func (s *server) devPreviewRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/dev-preview", s.getDevPreview)
	s.mux.HandleFunc("POST /api/sessions/{id}/dev-preview", s.setDevPreview)
	s.mux.HandleFunc("DELETE /api/sessions/{id}/dev-preview", s.deleteDevPreview)
	s.mux.HandleFunc("/api/preview-proxy/{targetId}", s.proxyDevPreview)
	s.mux.HandleFunc("/api/preview-proxy/{targetId}/{rest...}", s.proxyDevPreview)
}

func (s *server) getDevPreview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DevPreview == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "dev preview not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	target, err := s.cfg.DevPreview.Get(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"target": target})
}

func (s *server) setDevPreview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DevPreview == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "dev preview not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	var in app.DevPreviewInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	target, err := s.cfg.DevPreview.Set(r.Context(), id, in)
	if err != nil {
		if errors.Is(err, app.ErrDevPreview) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"target": target})
}

func (s *server) deleteDevPreview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DevPreview == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "dev preview not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	if err := s.cfg.DevPreview.Delete(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) proxyDevPreview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DevPreview == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "dev preview not configured"})
		return
	}
	targetID := r.PathValue("targetId")
	target, ok := s.cfg.DevPreview.Lookup(targetID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": app.ErrDevPreviewMissing.Error()})
		return
	}
	upstreamHost := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	upstreamURL := &url.URL{Scheme: "http", Host: upstreamHost}
	prefix := "/api/preview-proxy/" + target.ID

	rest := "/" + strings.TrimPrefix(r.PathValue("rest"), "/")
	if r.URL.Path == prefix {
		rest = "/"
	}

	proxy := &httputil.ReverseProxy{
		Transport: sharedLoopbackProxyClient,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstreamURL)
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			// Strip dsx auth token query parameter if present.
			q := pr.Out.URL.Query()
			q.Del("token")
			pr.Out.URL.RawQuery = q.Encode()
			pr.Out.Host = upstreamHost
			// Never leak dsx credentials or session cookies to the dev server.
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Real-IP")
			pr.Out.Header.Del("Forwarded")
			if target.Inspector && !isWebSocketUpgrade(pr.In) {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Rewrite redirects targeting the dev server back through the proxy prefix.
			if loc := resp.Header.Get("Location"); loc != "" {
				if rewritten := rewritePreviewLocation(loc, upstreamHost, prefix); rewritten != "" {
					resp.Header.Set("Location", rewritten)
				}
			}
			// Prevent upstream cookies from colliding with dsx's gc_token.
			resp.Header.Del("Set-Cookie")
			// Allow embedding inside dsx's preview pane.
			resp.Header.Del("X-Frame-Options")
			// Ensure capability targetId never leaks via Referer, overriding any upstream header.
			resp.Header.Set("Referrer-Policy", "no-referrer")
			if !target.Inspector || resp.StatusCode != http.StatusOK {
				return nil
			}
			ct := strings.ToLower(resp.Header.Get("Content-Type"))
			if !strings.Contains(ct, "text/html") || resp.Header.Get("Content-Encoding") != "" {
				return nil
			}
			origBody := resp.Body
			body, err := io.ReadAll(io.LimitReader(origBody, maxDevPreviewHTMLBytes+1))
			if err != nil {
				_ = origBody.Close()
				return err
			}
			if len(body) > maxDevPreviewHTMLBytes {
				resp.Body = compositeReadCloser{
					Reader: io.MultiReader(bytes.NewReader(body), origBody),
					Closer: origBody,
				}
				return nil
			}
			_ = origBody.Close()
			injected := injectPreviewBridge(body, target.Nonce, prefix)
			resp.Body = io.NopCloser(bytes.NewReader(injected))
			resp.ContentLength = int64(len(injected))
			resp.Header.Set("Content-Length", strconv.Itoa(len(injected)))
			resp.Header.Del("ETag")
			resp.Header.Set("Cache-Control", "no-store")
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			status := http.StatusBadGateway
			msg := "dev preview upstream error"
			if errors.Is(err, errLoopbackOnly) {
				status = http.StatusForbidden
				msg = "dev preview allows loopback targets only"
			} else {
				log.Printf("dev preview upstream error: %v", err)
			}
			writeJSON(rw, status, map[string]string{"error": msg})
		},
	}
	proxy.ServeHTTP(w, r)
}

func loopbackDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errLoopbackOnly, err)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	if ip := net.ParseIP(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")); ip != nil {
		if !ip.IsLoopback() {
			return nil, fmt.Errorf("%w: %s", errLoopbackOnly, ip.String())
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("%w: lookup %q failed", errLoopbackOnly, host)
	}
	for _, a := range addrs {
		if !a.IP.IsLoopback() {
			return nil, fmt.Errorf("%w: %s resolved to non-loopback %s", errLoopbackOnly, host, a.IP.String())
		}
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(addrs[0].IP.String(), port))
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func rewritePreviewLocation(loc, upstreamHost, prefix string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	if u.Host == "" && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, prefix) {
		u.Path = prefix + u.Path
		return u.String()
	}
	if strings.EqualFold(u.Host, upstreamHost) {
		u.Scheme = ""
		u.Host = ""
		u.Path = prefix + "/" + strings.TrimPrefix(u.Path, "/")
		return u.String()
	}
	return ""
}

//go:embed dev_preview_bridge.js
var previewBridgeJS string

func injectPreviewBridge(html []byte, nonce, prefix string) []byte {
	nonceJSON, err := json.Marshal(nonce)
	if err != nil {
		return html
	}
	prefixJSON, err := json.Marshal(prefix)
	if err != nil {
		return html
	}
	body := strings.NewReplacer("__NONCE__", string(nonceJSON), "__PREFIX__", string(prefixJSON)).Replace(previewBridgeJS)
	script := `<script data-chamber-preview-bridge="1">` + body + `</script>`

	lower := bytes.ToLower(html)
	if idx := bytes.Index(lower, []byte("<head>")); idx >= 0 {
		pos := idx + len("<head>")
		out := make([]byte, 0, len(html)+len(script))
		out = append(out, html[:pos]...)
		out = append(out, script...)
		out = append(out, html[pos:]...)
		return out
	}
	if idx := bytes.LastIndex(lower, []byte("</body>")); idx >= 0 {
		out := make([]byte, 0, len(html)+len(script))
		out = append(out, html[:idx]...)
		out = append(out, script...)
		out = append(out, html[idx:]...)
		return out
	}
	return append(append([]byte(nil), html...), script...)
}
