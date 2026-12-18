package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrDevPreview        = errors.New("invalid dev preview configuration")
	ErrDevPreviewMissing = errors.New("dev preview target not found")
)

type DevPreviewInput struct {
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port"`
	Path      string `json:"path,omitempty"`
	Inspector bool   `json:"inspector"`
}

type DevPreviewTarget struct {
	ID        string           `json:"id"`
	SessionID domain.SessionID `json:"sessionId"`
	Host      string           `json:"host"`
	Port      int              `json:"port"`
	Path      string           `json:"path"`
	Inspector bool             `json:"inspector"`
	Nonce     string           `json:"nonce"`
	ProxyURL  string           `json:"proxyUrl"`
	CreatedAt time.Time        `json:"createdAt"`
}

// DevPreviewRegistry holds in-memory loopback dev-server preview targets
// explicitly configured by the owner per session. No credentials are persisted.
type DevPreviewRegistry struct {
	sessions  SessionRepo
	mu        sync.RWMutex
	bySession map[domain.SessionID]DevPreviewTarget
	byID      map[string]DevPreviewTarget
}

func NewDevPreviewRegistry(sessions SessionRepo) *DevPreviewRegistry {
	return &DevPreviewRegistry{
		sessions:  sessions,
		bySession: map[domain.SessionID]DevPreviewTarget{},
		byID:      map[string]DevPreviewTarget{},
	}
}

func (r *DevPreviewRegistry) Set(ctx context.Context, sessionID domain.SessionID, in DevPreviewInput) (DevPreviewTarget, error) {
	if r.sessions != nil {
		if _, err := r.sessions.Get(ctx, sessionID); err != nil {
			return DevPreviewTarget{}, err
		}
	}
	host, err := NormalizeLoopbackHost(in.Host)
	if err != nil {
		return DevPreviewTarget{}, err
	}
	if in.Port < 1 || in.Port > 65535 {
		return DevPreviewTarget{}, fmt.Errorf("%w: port must be between 1 and 65535", ErrDevPreview)
	}
	cleanPath, err := normalizePreviewPath(in.Path)
	if err != nil {
		return DevPreviewTarget{}, err
	}
	id := randomPreviewToken(16)
	nonce := randomPreviewToken(16)
	target := DevPreviewTarget{
		ID:        id,
		SessionID: sessionID,
		Host:      host,
		Port:      in.Port,
		Path:      cleanPath,
		Inspector: in.Inspector,
		Nonce:     nonce,
		ProxyURL:  "/api/preview-proxy/" + id + cleanPath,
		CreatedAt: time.Now().UTC(),
	}
	r.mu.Lock()
	if prev, ok := r.bySession[sessionID]; ok {
		delete(r.byID, prev.ID)
	}
	r.bySession[sessionID] = target
	r.byID[id] = target
	r.mu.Unlock()
	return target, nil
}

func (r *DevPreviewRegistry) Get(ctx context.Context, sessionID domain.SessionID) (*DevPreviewTarget, error) {
	if r.sessions != nil {
		if _, err := r.sessions.Get(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	r.mu.RLock()
	target, ok := r.bySession[sessionID]
	r.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	return &target, nil
}

func (r *DevPreviewRegistry) Lookup(targetID string) (DevPreviewTarget, bool) {
	r.mu.RLock()
	target, ok := r.byID[targetID]
	r.mu.RUnlock()
	return target, ok
}

func (r *DevPreviewRegistry) Delete(ctx context.Context, sessionID domain.SessionID) error {
	if r.sessions != nil {
		if _, err := r.sessions.Get(ctx, sessionID); err != nil {
			return err
		}
	}
	r.mu.Lock()
	if prev, ok := r.bySession[sessionID]; ok {
		delete(r.byID, prev.ID)
		delete(r.bySession, sessionID)
	}
	r.mu.Unlock()
	return nil
}

// NormalizeLoopbackHost accepts only loopback hosts (empty, localhost,
// 127.0.0.1, ::1, or any 127.0.0.0/8 IP) and rejects all external/LAN hosts.
func NormalizeLoopbackHost(raw string) (string, error) {
	h := strings.TrimSpace(strings.ToLower(raw))
	if h == "" || h == "localhost" {
		return "127.0.0.1", nil
	}
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%w: only loopback hosts (127.0.0.1, ::1, localhost) are allowed", ErrDevPreview)
	}
	return ip.String(), nil
}

func normalizePreviewPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "/", nil
	}
	if strings.ContainsAny(p, "\r\n\x00") {
		return "", fmt.Errorf("%w: invalid preview path", ErrDevPreview)
	}
	if strings.Contains(p, "://") || strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("%w: preview path must be relative to the dev server root", ErrDevPreview)
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", fmt.Errorf("%w: invalid preview path", ErrDevPreview)
	}
	return u.RequestURI(), nil
}

func randomPreviewToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
