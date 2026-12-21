package nativecore

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrNativeMCP = errors.New("invalid Native MCP settings")
	mcpName      = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	mcpEnvName   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	mcpHeader    = regexp.MustCompile(`^[a-zA-Z0-9!#$%&'*+.^_` + "`" + `|~-]+$`)
)

type NativeMCPEntry struct {
	domain.MCPConnection
	Enabled bool   `json:"enabled"`
	Scope   string `json:"scope"`
}

type NativeMCPList struct {
	Project string           `json:"project,omitempty"`
	Servers []NativeMCPEntry `json:"servers"`
}

type NativeMCPRepo interface {
	ListNativeMCP(context.Context, string) ([]NativeMCPEntry, error)
	SaveNativeMCP(context.Context, string, NativeMCPEntry) error
	DeleteNativeMCP(context.Context, string, string) error
}

type NativeMCPSettings struct {
	repo             NativeMCPRepo
	sessions         app.SessionRepo
	projectRoot      func(context.Context, string) (string, error)
	startup          []domain.MCPConnection
	sessionOverrides NativeSessionOverridesRepo
}

func NewNativeMCPSettings(repo NativeMCPRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error), startup []domain.MCPConnection) *NativeMCPSettings {
	return &NativeMCPSettings{repo: repo, sessions: sessions, projectRoot: projectRoot, startup: startup}
}

// WithSessionOverrides attaches per-session enable/disable overrides to MCP resolution.
func (s *NativeMCPSettings) WithSessionOverrides(repo NativeSessionOverridesRepo) *NativeMCPSettings {
	s.sessionOverrides = repo
	return s
}

func (s *NativeMCPSettings) List(ctx context.Context, id domain.SessionID) (NativeMCPList, error) {
	project, err := s.project(ctx, id)
	if err != nil {
		return NativeMCPList{}, err
	}
	list := NativeMCPList{Project: project, Servers: []NativeMCPEntry{}}
	for _, cfg := range s.startup {
		list.Servers = append(list.Servers, NativeMCPEntry{MCPConnection: cfg, Enabled: true, Scope: "startup"})
	}
	personal, err := s.repo.ListNativeMCP(ctx, "")
	if err != nil {
		return NativeMCPList{}, err
	}
	for _, entry := range personal {
		entry.Scope = "personal"
		list.Servers = append(list.Servers, entry)
	}
	if project != "" {
		entries, err := s.repo.ListNativeMCP(ctx, project)
		if err != nil {
			return NativeMCPList{}, err
		}
		for _, entry := range entries {
			entry.Scope = "project"
			list.Servers = append(list.Servers, entry)
		}
	}
	return list, nil
}

func (s *NativeMCPSettings) Effective(ctx context.Context, id domain.SessionID) ([]domain.MCPConnection, error) {
	list, err := s.List(ctx, id)
	if err != nil {
		return nil, err
	}
	allByName := make(map[string]domain.MCPConnection)
	enabledByName := make(map[string]bool)
	for _, entry := range list.Servers {
		allByName[entry.Name] = entry.MCPConnection
		enabledByName[entry.Name] = entry.Enabled
	}
	if id != "" && s.sessionOverrides != nil {
		if overrides, err := s.sessionOverrides.LoadNativeSessionOverrides(ctx, id); err == nil {
			for name, enabled := range overrides.MCP {
				if _, exists := allByName[name]; exists {
					enabledByName[name] = enabled
				}
			}
		}
	}
	result := make([]domain.MCPConnection, 0, len(allByName))
	for name, cfg := range allByName {
		if enabledByName[name] {
			result = append(result, cfg)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func (s *NativeMCPSettings) Save(ctx context.Context, id domain.SessionID, scope string, entry NativeMCPEntry) error {
	project, err := s.scope(ctx, id, scope)
	if err != nil {
		return err
	}
	if err := validateMCPConnection(entry.MCPConnection); err != nil {
		return err
	}
	return s.repo.SaveNativeMCP(ctx, project, entry)
}

func (s *NativeMCPSettings) Delete(ctx context.Context, id domain.SessionID, scope, name string) error {
	project, err := s.scope(ctx, id, scope)
	if err != nil {
		return err
	}
	if !mcpName.MatchString(name) {
		return fmt.Errorf("%w: invalid server name", ErrNativeMCP)
	}
	return s.repo.DeleteNativeMCP(ctx, project, name)
}

func (s *NativeMCPSettings) scope(ctx context.Context, id domain.SessionID, scope string) (string, error) {
	switch {
	case scope == "personal":
		return "", nil
	case scope == "project" && id != "":
		return s.project(ctx, id)
	default:
		return "", fmt.Errorf("%w: select Personal or a project with an open session", ErrNativeMCP)
	}
}

func (s *NativeMCPSettings) project(ctx context.Context, id domain.SessionID) (string, error) {
	if id == "" {
		return "", nil
	}
	snap, err := s.sessions.Get(ctx, id)
	if err != nil {
		return "", err
	}
	dir := snap.Cwd
	if snap.Worktree != nil {
		dir = snap.Worktree.Repo
	}
	if root, err := s.projectRoot(ctx, dir); err == nil {
		return filepath.Clean(root), nil
	}
	return filepath.Clean(dir), ctx.Err()
}

func validateMCPConnection(cfg domain.MCPConnection) error {
	switch {
	case !mcpName.MatchString(cfg.Name):
		return fmt.Errorf("%w: use 1–32 lowercase letters, digits, hyphens or underscores for the server name", ErrNativeMCP)
	case (cfg.Command == "") == (cfg.URL == ""):
		return fmt.Errorf("%w: enter either a command or an HTTP URL", ErrNativeMCP)
	case cfg.Command != "" && (strings.TrimSpace(cfg.Command) != cfg.Command || len(cfg.HeaderEnv) != 0):
		return fmt.Errorf("%w: enter an executable and its arguments in separate fields", ErrNativeMCP)
	case cfg.URL != "":
		u, err := url.Parse(cfg.URL)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
			u.Fragment != "" || len(cfg.Args) != 0 || len(cfg.Env) != 0 {
			return fmt.Errorf("%w: enter an absolute HTTP(S) URL and use header environment references for credentials", ErrNativeMCP)
		}
	}
	for name, source := range cfg.Env {
		if !mcpEnvName.MatchString(name) || !mcpEnvName.MatchString(source) {
			return fmt.Errorf("%w: use environment variable names for local environment references", ErrNativeMCP)
		}
	}
	headers := make(map[string]bool, len(cfg.HeaderEnv))
	for name, source := range cfg.HeaderEnv {
		key := strings.ToLower(name)
		if !mcpHeader.MatchString(name) || !mcpEnvName.MatchString(source) || headers[key] {
			return fmt.Errorf("%w: use HTTP header names and environment variable names for remote header references", ErrNativeMCP)
		}
		headers[key] = true
	}
	return nil
}
