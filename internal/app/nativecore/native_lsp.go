package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrNativeLSP   = errors.New("invalid Native LSP settings")
	lspExtPattern  = regexp.MustCompile(`^\.[^./\\]{1,31}$`)
	lspLangPattern = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,64}$`)
)

const (
	maxLSPServersPerScope = 64
	maxLSPServerJSONBytes = 64 << 10
	maxLSPArgs            = 32
	maxLSPArgBytes        = 4096
	maxLSPExtensions      = 32
	maxLSPEnv             = 32
)

type LSPServer struct {
	Name       string            `json:"name"`
	Enabled    bool              `json:"enabled"`
	Scope      string            `json:"scope,omitempty"`
	Command    string            `json:"command"`
	Args       []string          `json:"args,omitempty"`
	Extensions map[string]string `json:"extensions"`
	Env        map[string]string `json:"env,omitempty"`
}

type NativeLSPList struct {
	Project string      `json:"project,omitempty"`
	Servers []LSPServer `json:"servers"`
}

type NativeLSPRepo interface {
	ListNativeLSP(ctx context.Context, project string) ([]LSPServer, error)
	SaveNativeLSP(ctx context.Context, project string, entry LSPServer) error
	DeleteNativeLSP(ctx context.Context, project, name string) error
}

type NativeLSPSettings struct {
	repo        NativeLSPRepo
	sessions    app.SessionRepo
	projectRoot func(context.Context, string) (string, error)
}

func NewNativeLSPSettings(repo NativeLSPRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error)) *NativeLSPSettings {
	return &NativeLSPSettings{repo: repo, sessions: sessions, projectRoot: projectRoot}
}

func (s *NativeLSPSettings) List(ctx context.Context, id domain.SessionID) (NativeLSPList, error) {
	project, err := s.project(ctx, id)
	if err != nil {
		return NativeLSPList{}, err
	}
	return s.listProject(ctx, project)
}

func (s *NativeLSPSettings) listProject(ctx context.Context, project string) (NativeLSPList, error) {
	list := NativeLSPList{Project: project, Servers: []LSPServer{}}
	personal, err := s.repo.ListNativeLSP(ctx, "")
	if err != nil {
		return NativeLSPList{}, err
	}
	for _, entry := range personal {
		entry.Scope = "personal"
		list.Servers = append(list.Servers, entry)
	}
	if project != "" {
		entries, err := s.repo.ListNativeLSP(ctx, project)
		if err != nil {
			return NativeLSPList{}, err
		}
		for _, entry := range entries {
			entry.Scope = "project"
			list.Servers = append(list.Servers, entry)
		}
	}
	return list, nil
}

func (s *NativeLSPSettings) Effective(ctx context.Context, id domain.SessionID) ([]LSPServer, error) {
	list, err := s.List(ctx, id)
	return effectiveLSP(list, err)
}

func (s *NativeLSPSettings) EffectiveForRequest(ctx context.Context, request app.StartRequest) ([]LSPServer, error) {
	if request.SessionID != "" && s.sessions != nil {
		project, err := s.project(ctx, request.SessionID)
		if err == nil {
			list, err := s.listProject(ctx, project)
			return effectiveLSP(list, err)
		}
		if !errors.Is(err, app.ErrSessionNotFound) {
			return nil, err
		}
	}
	project := s.projectLocation(ctx, request.Cwd, request.WorktreeRepo, request.ChatWorkspace)
	list, err := s.listProject(ctx, project)
	return effectiveLSP(list, err)
}

func effectiveLSP(list NativeLSPList, err error) ([]LSPServer, error) {
	if err != nil {
		return nil, err
	}
	byName := make(map[string]LSPServer)
	for _, entry := range list.Servers {
		if entry.Enabled {
			byName[entry.Name] = entry
		} else {
			delete(byName, entry.Name)
		}
	}
	result := make([]LSPServer, 0, len(byName))
	for _, cfg := range byName {
		result = append(result, cfg)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	seenExt := make(map[string]string)
	for _, srv := range result {
		for ext := range srv.Extensions {
			norm := strings.ToLower(strings.TrimSpace(ext))
			if prev, exists := seenExt[norm]; exists {
				return nil, fmt.Errorf("%w: extension %q is claimed by both %q and %q", ErrNativeLSP, norm, prev, srv.Name)
			}
			seenExt[norm] = srv.Name
		}
	}
	return result, nil
}

func (s *NativeLSPSettings) Save(ctx context.Context, id domain.SessionID, scope string, entry LSPServer) error {
	project, err := s.scope(ctx, id, scope)
	if err != nil {
		return err
	}
	normalized, err := ValidateLSPServer(entry)
	if err != nil {
		return err
	}
	normalized.Scope = scope
	existing, err := s.repo.ListNativeLSP(ctx, project)
	if err != nil {
		return err
	}
	exists := false
	for _, e := range existing {
		if e.Name == normalized.Name {
			exists = true
			break
		}
	}
	if !exists && len(existing) >= maxLSPServersPerScope {
		return fmt.Errorf("%w: at most %d LSP servers per scope", ErrNativeLSP, maxLSPServersPerScope)
	}
	return s.repo.SaveNativeLSP(ctx, project, normalized)
}

func (s *NativeLSPSettings) Delete(ctx context.Context, id domain.SessionID, scope, name string) error {
	project, err := s.scope(ctx, id, scope)
	if err != nil {
		return err
	}
	if !mcpName.MatchString(name) {
		return fmt.Errorf("%w: invalid server name", ErrNativeLSP)
	}
	return s.repo.DeleteNativeLSP(ctx, project, name)
}

func (s *NativeLSPSettings) scope(ctx context.Context, id domain.SessionID, scope string) (string, error) {
	switch scope {
	case "personal":
		return "", nil
	case "project":
		project, err := s.project(ctx, id)
		if err != nil {
			return "", err
		}
		if project == "" {
			return "", fmt.Errorf("%w: open a session to change project LSP servers", ErrNativeLSP)
		}
		return project, nil
	default:
		return "", fmt.Errorf("%w: unknown scope %q", ErrNativeLSP, scope)
	}
}

func (s *NativeLSPSettings) project(ctx context.Context, id domain.SessionID) (string, error) {
	if id == "" || s.sessions == nil {
		return "", nil
	}
	session, err := s.sessions.Get(ctx, id)
	if err != nil {
		return "", err
	}
	worktreeRepo := ""
	if session.Worktree != nil {
		worktreeRepo = session.Worktree.Repo
	}
	return s.projectLocation(ctx, session.Cwd, worktreeRepo, session.ChatWorkspace), nil
}

func (s *NativeLSPSettings) projectLocation(ctx context.Context, cwd, worktreeRepo string, chatWorkspace domain.SessionID) string {
	if chatWorkspace != "" {
		return ""
	}
	dir := cwd
	if worktreeRepo != "" {
		dir = worktreeRepo
	}
	if s.projectRoot != nil {
		if root, err := s.projectRoot(ctx, dir); err == nil && root != "" {
			return filepath.Clean(root)
		}
	}
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
}

func ValidateLSPServer(in LSPServer) (LSPServer, error) {
	if !mcpName.MatchString(in.Name) {
		return LSPServer{}, fmt.Errorf("%w: name must match ^[a-z0-9_-]{1,32}$", ErrNativeLSP)
	}
	if in.Command == "" || strings.TrimSpace(in.Command) != in.Command || strings.ContainsRune(in.Command, 0) || len(in.Command) > 1024 {
		return LSPServer{}, fmt.Errorf("%w: command must be non-empty, trimmed, without NUL, <= 1024 bytes", ErrNativeLSP)
	}
	if len(in.Args) > maxLSPArgs {
		return LSPServer{}, fmt.Errorf("%w: args exceed %d items", ErrNativeLSP, maxLSPArgs)
	}
	args := make([]string, len(in.Args))
	for i, arg := range in.Args {
		if len(arg) > maxLSPArgBytes || strings.ContainsRune(arg, 0) {
			return LSPServer{}, fmt.Errorf("%w: invalid argument at index %d", ErrNativeLSP, i)
		}
		args[i] = arg
	}
	if len(in.Extensions) == 0 || len(in.Extensions) > maxLSPExtensions {
		return LSPServer{}, fmt.Errorf("%w: extensions must contain 1..%d entries", ErrNativeLSP, maxLSPExtensions)
	}
	exts := make(map[string]string, len(in.Extensions))
	for rawExt, rawLang := range in.Extensions {
		ext := strings.ToLower(strings.TrimSpace(rawExt))
		if ext != "" && !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if !lspExtPattern.MatchString(ext) {
			return LSPServer{}, fmt.Errorf("%w: invalid file extension %q", ErrNativeLSP, rawExt)
		}
		lang := strings.TrimSpace(rawLang)
		if !lspLangPattern.MatchString(lang) {
			return LSPServer{}, fmt.Errorf("%w: invalid languageId %q for %q", ErrNativeLSP, rawLang, ext)
		}
		if _, dup := exts[ext]; dup {
			return LSPServer{}, fmt.Errorf("%w: duplicate extension %q after normalization", ErrNativeLSP, ext)
		}
		exts[ext] = lang
	}
	if len(in.Env) > maxLSPEnv {
		return LSPServer{}, fmt.Errorf("%w: env exceeds %d entries", ErrNativeLSP, maxLSPEnv)
	}
	var env map[string]string
	if len(in.Env) > 0 {
		env = make(map[string]string, len(in.Env))
		for k, v := range in.Env {
			if !mcpEnvName.MatchString(k) || !mcpEnvName.MatchString(v) {
				return LSPServer{}, fmt.Errorf("%w: invalid env mapping %q=%q (use host variable names only)", ErrNativeLSP, k, v)
			}
			env[k] = v
		}
	}
	out := LSPServer{
		Name:       in.Name,
		Enabled:    in.Enabled,
		Scope:      in.Scope,
		Command:    in.Command,
		Args:       args,
		Extensions: exts,
		Env:        env,
	}
	if raw, err := json.Marshal(out); err != nil || len(raw) > maxLSPServerJSONBytes {
		return LSPServer{}, fmt.Errorf("%w: server config exceeds %d bytes", ErrNativeLSP, maxLSPServerJSONBytes)
	}
	return out, nil
}
