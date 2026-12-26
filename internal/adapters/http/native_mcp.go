package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/igorzygin/dsx/internal/app/nativecore"
	"github.com/igorzygin/dsx/internal/domain"
)

// MCPOAuthService manages OAuth 2.0 PKCE flows and token status for remote HTTP MCP servers.
type MCPOAuthService interface {
	StartAuth(ctx context.Context, serverName, serverURL, redirectURI, clientID, scope string) (string, error)
	HandleCallback(ctx context.Context, serverName, state, code string) error
	Disconnect(ctx context.Context, serverURL string) error
	ConnectedKeys(ctx context.Context) (map[string]bool, error)
}

func (s *server) nativeMCPRoutes() {
	if s.cfg.NativeMCP == nil {
		return
	}
	s.mux.HandleFunc("GET /api/native/mcp", s.listNativeMCP)
	s.mux.HandleFunc("PUT /api/native/mcp/{scope}/{name}", s.changeNativeMCP)
	s.mux.HandleFunc("DELETE /api/native/mcp/{scope}/{name}", s.changeNativeMCP)
	if s.cfg.NativeMCPInspector != nil {
		s.mux.HandleFunc("POST /api/native/mcp/test", s.testNativeMCP)
	}
	if s.cfg.NativeMCPOAuth != nil {
		s.mux.HandleFunc("POST /api/native/mcp/{name}/oauth/start", s.startNativeMCPOAuth)
		s.mux.HandleFunc("GET /api/native/mcp/{name}/oauth/callback", s.callbackNativeMCPOAuth)
		s.mux.HandleFunc("DELETE /api/native/mcp/{name}/oauth", s.disconnectNativeMCPOAuth)
	}
}

func (s *server) listNativeMCP(w http.ResponseWriter, r *http.Request) {
	list, err := s.cfg.NativeMCP.List(r.Context(), domain.SessionID(r.URL.Query().Get("session")))
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.cfg.NativeMCPOAuth == nil {
		writeJSON(w, http.StatusOK, list)
		return
	}
	keys, err := s.cfg.NativeMCPOAuth.ConnectedKeys(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	connected := map[string]bool{}
	for _, srv := range list.Servers {
		if srv.URL != "" && keys[strings.TrimRight(strings.TrimSpace(srv.URL), "/")] {
			connected[srv.Scope+":"+srv.Name] = true
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Project        string                      `json:"project"`
		Servers        []nativecore.NativeMCPEntry `json:"servers"`
		OAuthConnected map[string]bool             `json:"oauthConnected"`
	}{
		Project:        list.Project,
		Servers:        list.Servers,
		OAuthConnected: connected,
	})
}

func (s *server) changeNativeMCP(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), domain.SessionID(r.URL.Query().Get("session"))
	scope, name := r.PathValue("scope"), r.PathValue("name")
	var err error
	if r.Method == http.MethodDelete {
		err = s.cfg.NativeMCP.Delete(ctx, id, scope, name)
	} else {
		var entry nativecore.NativeMCPEntry
		if !decode(w, r, &entry) {
			return
		}
		entry.Name, entry.Scope = name, scope
		err = s.cfg.NativeMCP.Save(ctx, id, scope, entry)
	}
	switch {
	case err == nil:
		s.listNativeMCP(w, r)
	case errors.Is(err, nativecore.ErrNativeMCP):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) findRemoteMCPServer(ctx context.Context, session domain.SessionID, scope, name string) (nativecore.NativeMCPEntry, bool, error) {
	list, err := s.cfg.NativeMCP.List(ctx, session)
	if err != nil {
		return nativecore.NativeMCPEntry{}, false, err
	}
	for _, srv := range list.Servers {
		if srv.Name == name && (scope == "" || srv.Scope == scope) && srv.URL != "" {
			return srv, true, nil
		}
	}
	return nativecore.NativeMCPEntry{}, false, nil
}

func requestOriginURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

func (s *server) startNativeMCPOAuth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	sessionID := domain.SessionID(r.URL.Query().Get("session"))
	var body struct {
		Scope      string `json:"scope"`
		ClientID   string `json:"clientId"`
		OAuthScope string `json:"oauthScope"`
	}
	if !decodeOptional(w, r, &body) {
		return
	}
	srv, ok, err := s.findRemoteMCPServer(ctx, sessionID, body.Scope, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "remote HTTP MCP server not found"})
		return
	}
	redirectURI := requestOriginURL(r) + "/api/native/mcp/" + url.PathEscape(name) + "/oauth/callback"
	authURL, err := s.cfg.NativeMCPOAuth.StartAuth(ctx, name, srv.URL, redirectURI, body.ClientID, body.OAuthScope)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorizeUrl": authURL})
}

func (s *server) callbackNativeMCPOAuth(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	q := r.URL.Query()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if oauthErr := q.Get("error"); oauthErr != "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, "<!doctype html><html><body><p>MCP OAuth failed: %s</p></body></html>", html.EscapeString(oauthErr))
		return
	}
	if err := s.cfg.NativeMCPOAuth.HandleCallback(r.Context(), name, q.Get("state"), q.Get("code")); err != nil {
		log.Printf("mcp oauth callback for %q failed: %v", name, err)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, "<!doctype html><html><body><p>MCP OAuth callback failed. Please try connecting again.</p></body></html>")
		return
	}
	// Marshaling a plain Go string cannot fail.
	nameJSON, _ := json.Marshal(name)
	_, _ = fmt.Fprintf(w, `<!doctype html><html><body><p>Connected MCP server %s. You may close this window.</p><script>try{if(window.opener){window.opener.postMessage({type:'mcp-oauth:done',name:%s},window.location.origin);}}catch(_){}</script></body></html>`,
		html.EscapeString(name), string(nameJSON))
}

func (s *server) disconnectNativeMCPOAuth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	sessionID := domain.SessionID(r.URL.Query().Get("session"))
	scope := r.URL.Query().Get("scope")
	srv, ok, err := s.findRemoteMCPServer(ctx, sessionID, scope, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "remote HTTP MCP server not found"})
		return
	}
	if err := s.cfg.NativeMCPOAuth.Disconnect(ctx, srv.URL); err != nil {
		s.fail(w, err)
		return
	}
	s.listNativeMCP(w, r)
}

func (s *server) testNativeMCP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sessionID := domain.SessionID(r.URL.Query().Get("session"))
	var body struct {
		Scope string                `json:"scope,omitempty"`
		Name  string                `json:"name"`
		Entry *domain.MCPConnection `json:"server,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	var cfg domain.MCPConnection
	if body.Entry != nil {
		cfg = *body.Entry
		if cfg.Name == "" {
			cfg.Name = body.Name
		}
	} else {
		list, err := s.cfg.NativeMCP.List(ctx, sessionID)
		if err != nil {
			s.fail(w, err)
			return
		}
		found := false
		for _, srv := range list.Servers {
			if srv.Name == body.Name && (body.Scope == "" || srv.Scope == body.Scope) {
				cfg = srv.MCPConnection
				found = true
				break
			}
		}
		if !found {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "MCP server not found"})
			return
		}
	}
	cwd, err := s.resolveSkillCwd(ctx, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	res := s.cfg.NativeMCPInspector(ctx, cfg, cwd)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}
