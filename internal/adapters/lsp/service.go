package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type routeTarget struct {
	server      nativecore.LSPServer
	fingerprint string
	languageID  string
}

type poolKey struct {
	name        string
	fingerprint string
	workspace   string
}

type poolEntry struct {
	ready chan struct{}
	inst  *instance
	err   error
}

// Service manages lazy per-(server, config, workspace) stdio LSP instances for
// one Native runtime session.
type Service struct {
	load func(context.Context) ([]nativecore.LSPServer, error)

	mu        sync.Mutex
	closed    bool
	available bool
	routes    map[string]routeTarget
	pool      map[poolKey]*poolEntry
}

func NewService(load func(context.Context) ([]nativecore.LSPServer, error)) *Service {
	return &Service{
		load:   load,
		routes: map[string]routeTarget{},
		pool:   map[poolKey]*poolEntry{},
	}
}

func serverFingerprint(s nativecore.LSPServer) string {
	b, _ := json.Marshal(struct {
		Command    string            `json:"command"`
		Args       []string          `json:"args,omitempty"`
		Extensions map[string]string `json:"extensions"`
		Env        map[string]string `json:"env,omitempty"`
	}{s.Command, s.Args, s.Extensions, s.Env})
	return string(b)
}

func (s *Service) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

// Prepare reloads effective server configs, tears down changed or removed
// instances, and reports whether tool advertisement changed.
func (s *Service) Prepare(ctx context.Context) ([]string, error) {
	if s.load == nil {
		return nil, nil
	}
	servers, err := s.load(ctx)
	if err != nil {
		s.mu.Lock()
		wasAvailable := s.available
		s.available = false
		s.routes = map[string]routeTarget{}
		toClose := s.drainPoolLocked(nil)
		s.mu.Unlock()
		for _, inst := range toClose {
			inst.Close()
		}
		if wasAvailable {
			return []string{"lsp"}, err
		}
		return nil, err
	}

	nextRoutes := make(map[string]routeTarget)
	keepFingerprints := make(map[string]string, len(servers))
	for _, srv := range servers {
		if !srv.Enabled {
			continue
		}
		fp := serverFingerprint(srv)
		keepFingerprints[srv.Name] = fp
		for rawExt, lang := range srv.Extensions {
			ext := strings.ToLower(strings.TrimSpace(rawExt))
			if prev, exists := nextRoutes[ext]; exists {
				s.mu.Lock()
				wasAvailable := s.available
				s.available = false
				s.routes = map[string]routeTarget{}
				toClose := s.drainPoolLocked(nil)
				s.mu.Unlock()
				for _, inst := range toClose {
					inst.Close()
				}
				conflictErr := fmt.Errorf("%w: extension %q claimed by both %q and %q", nativecore.ErrNativeLSP, ext, prev.server.Name, srv.Name)
				if wasAvailable {
					return []string{"lsp"}, conflictErr
				}
				return nil, conflictErr
			}
			nextRoutes[ext] = routeTarget{server: srv, fingerprint: fp, languageID: lang}
		}
	}

	s.mu.Lock()
	wasAvailable := s.available
	s.routes = nextRoutes
	s.available = len(nextRoutes) > 0
	toClose := s.drainPoolLocked(keepFingerprints)
	changed := wasAvailable != s.available
	s.mu.Unlock()

	for _, inst := range toClose {
		inst.Close()
	}
	if changed {
		return []string{"lsp"}, nil
	}
	return nil, nil
}

func (s *Service) drainPoolLocked(keep map[string]string) []*instance {
	var closing []*instance
	for k, entry := range s.pool {
		if keep != nil && keep[k.name] == k.fingerprint {
			continue
		}
		delete(s.pool, k)
		select {
		case <-entry.ready:
			if entry.inst != nil {
				closing = append(closing, entry.inst)
			}
		default:
			// Still initializing; wait in background and close once finished.
			go func(e *poolEntry) {
				<-e.ready
				if e.inst != nil {
					e.inst.Close()
				}
			}(entry)
		}
	}
	return closing
}

func isTransportRetryable(err error) bool {
	var lerr *app.LspError
	if !errors.As(err, &lerr) {
		return false
	}
	switch lerr.Code {
	case app.LspErrServerExited, app.LspErrProtocolError, app.LspErrMessageTooLarge:
		return true
	default:
		return false
	}
}

func (s *Service) Query(ctx context.Context, q app.LspQuery) (app.LspResult, error) {
	ext := finalExtension(q.FilePath)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return app.LspResult{}, &app.LspError{Code: app.LspErrUnavailable, Message: "LSP service is closed"}
	}
	target, ok := s.routes[ext]
	s.mu.Unlock()
	if !ok {
		return app.LspResult{}, &app.LspError{Code: app.LspErrUnavailable, Message: fmt.Sprintf("no enabled LSP server configured for %q", q.FilePath)}
	}

	ws, err := canonicalWorkspace(q.WorkspaceRoot)
	if err != nil {
		return app.LspResult{}, err
	}
	// Validate file existence & workspace containment before spawning any server.
	if _, _, err := readWorkspaceSource(ws, q.FilePath); err != nil {
		return app.LspResult{}, err
	}

	key := poolKey{name: target.server.Name, fingerprint: target.fingerprint, workspace: ws}
	for attempt := 0; attempt < 2; attempt++ {
		inst, err := s.getOrStart(ctx, key, target.server)
		if err != nil {
			return app.LspResult{}, err
		}
		res, err := inst.query(ctx, q, target.languageID)
		if err == nil {
			return res, nil
		}
		if attempt == 0 && isTransportRetryable(err) && ctx.Err() == nil {
			s.evict(key, inst)
			inst.Close()
			continue
		}
		if inst.isDead() {
			s.evict(key, inst)
			inst.Close()
		}
		return app.LspResult{}, err
	}
	return app.LspResult{}, &app.LspError{Code: app.LspErrServerExited, Message: "LSP request failed after retry"}
}

func (s *Service) getOrStart(ctx context.Context, key poolKey, srv nativecore.LSPServer) (*instance, error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, &app.LspError{Code: app.LspErrUnavailable, Message: "LSP service is closed"}
		}
		if existing, ok := s.pool[key]; ok {
			s.mu.Unlock()
			select {
			case <-existing.ready:
				if existing.err != nil {
					return nil, existing.err
				}
				if existing.inst == nil || existing.inst.isDead() {
					s.evict(key, existing.inst)
					continue
				}
				return existing.inst, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		entry := &poolEntry{ready: make(chan struct{})}
		s.pool[key] = entry
		s.mu.Unlock()

		inst, err := startInstance(ctx, srv, key.workspace)
		entry.inst = inst
		entry.err = err
		close(entry.ready)

		if err != nil {
			s.mu.Lock()
			if s.pool[key] == entry {
				delete(s.pool, key)
			}
			s.mu.Unlock()
			return nil, err
		}
		s.mu.Lock()
		closed := s.closed || s.pool[key] != entry
		s.mu.Unlock()
		if closed {
			inst.Close()
			return nil, &app.LspError{Code: app.LspErrUnavailable, Message: "LSP service configuration changed during startup"}
		}
		return inst, nil
	}
}

func (s *Service) evict(key poolKey, inst *instance) {
	s.mu.Lock()
	if entry, ok := s.pool[key]; ok {
		select {
		case <-entry.ready:
			if entry.inst == inst {
				delete(s.pool, key)
			}
		default:
		}
	}
	s.mu.Unlock()
}

func (s *Service) Close() error {
	s.mu.Lock()
	s.closed = true
	s.available = false
	toClose := s.drainPoolLocked(nil)
	s.mu.Unlock()
	for _, inst := range toClose {
		inst.Close()
	}
	return nil
}

var _ app.LspService = (*Service)(nil)
