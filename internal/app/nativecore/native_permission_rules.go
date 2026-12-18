package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrNativePermissionRule        = errors.New("invalid Native permission rule")
	ErrNativePermissionRuleMissing = errors.New("native permission rule not found")
)

type NativePermissionRuleRepo interface {
	ListNativePermissionRules(context.Context, string) ([]domain.NativePermissionRule, error)
	SaveNativePermissionRule(context.Context, string, domain.NativePermissionRule) error
	DeleteNativePermissionRule(context.Context, string, int64) error
	AppliedNativePermissionFile(context.Context, string) (*NativePermissionFile, error)
	SaveNativePermissionFile(context.Context, string, *NativePermissionFile) error
}

type NativePermissionFileChange struct {
	Source         string `json:"source"`
	Version        string `json:"version"`
	AppliedVersion string `json:"appliedVersion,omitempty"`
}

type NativePermissionRuleList struct {
	Project            string                        `json:"project"`
	Rules              []domain.NativePermissionRule `json:"rules"`
	AppliedFile        *NativePermissionFile         `json:"appliedFile,omitempty"`
	ProjectFileChanged *NativePermissionFileChange   `json:"projectFileChanged,omitempty"`
}

type NativePermissionCheck func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error)

type NativePermissionRules struct {
	repo            NativePermissionRuleRepo
	sessions        app.SessionRepo
	projectRoot     func(context.Context, string) (string, error)
	resolvePath     func(string) (string, error)
	readProjectFile func(context.Context, string) (NativePermissionFile, error)
	checkoutRoot    func(context.Context, string) (string, error)
}

func NewNativePermissionRules(repo NativePermissionRuleRepo, sessions app.SessionRepo, projectRoot func(context.Context, string) (string, error), resolvePath func(string) (string, error)) *NativePermissionRules {
	return &NativePermissionRules{repo: repo, sessions: sessions, projectRoot: projectRoot, resolvePath: resolvePath}
}

func (s *NativePermissionRules) List(ctx context.Context, id domain.SessionID) (NativePermissionRuleList, error) {
	_, project, err := s.location(ctx, id)
	if err != nil {
		return NativePermissionRuleList{}, err
	}
	rules, err := s.repo.ListNativePermissionRules(ctx, project)
	list := NativePermissionRuleList{Project: project, Rules: rules}
	if err == nil && project != "" {
		list.AppliedFile, err = s.repo.AppliedNativePermissionFile(ctx, project)
		if err == nil && s.readProjectFile != nil {
			if current, readErr := s.readProjectFile(ctx, project); readErr == nil {
				appliedVersion := ""
				if list.AppliedFile != nil {
					appliedVersion = list.AppliedFile.Version
				}
				if appliedVersion != current.Version {
					list.ProjectFileChanged = &NativePermissionFileChange{
						Source:         current.Source,
						Version:        current.Version,
						AppliedVersion: appliedVersion,
					}
				}
			}
		}
	}
	return list, err
}

func (s *NativePermissionRules) Save(ctx context.Context, id domain.SessionID, rule domain.NativePermissionRule) error {
	rule.Tool = strings.TrimSpace(rule.Tool)
	if err := validateNativePermissionRule(rule); err != nil {
		return err
	}
	project, err := s.scope(ctx, id, rule.Scope)
	if err != nil {
		return err
	}
	return s.repo.SaveNativePermissionRule(ctx, project, rule)
}

func (s *NativePermissionRules) Delete(ctx context.Context, id domain.SessionID, scope string, ruleID int64) error {
	project, err := s.scope(ctx, id, scope)
	if err != nil {
		return err
	}
	return s.repo.DeleteNativePermissionRule(ctx, project, ruleID)
}

func (s *NativePermissionRules) scope(ctx context.Context, id domain.SessionID, scope string) (string, error) {
	switch scope {
	case "personal":
		return "", nil
	case "project":
		_, project, err := s.location(ctx, id)
		if err != nil || project != "" {
			return project, err
		}
	}
	return "", fmt.Errorf("%w: select Personal or open a project session", ErrNativePermissionRule)
}

func (s *NativePermissionRules) location(ctx context.Context, id domain.SessionID) (cwd, project string, err error) {
	if id == "" {
		return "", "", nil
	}
	snapshot, err := s.sessions.Get(ctx, id)
	if err != nil {
		return "", "", err
	}
	cwd = snapshot.Cwd
	if snapshot.Worktree != nil {
		project = snapshot.Worktree.Repo
	}
	project = s.permissionProject(ctx, cwd, project, snapshot.ChatWorkspace)
	return cwd, project, ctx.Err()
}

func (s *NativePermissionRules) permissionProject(ctx context.Context, cwd, worktreeRepo string, standalone domain.SessionID) string {
	if standalone != "" {
		return ""
	}
	project := cwd
	if worktreeRepo != "" {
		project = worktreeRepo
	}
	if root, err := s.projectRoot(ctx, project); err == nil {
		project = root
	}
	return s.canonicalPath(project)
}

func (s *NativePermissionRules) Bind(ctx context.Context, request app.StartRequest) NativePermissionCheck {
	project := s.permissionProject(ctx, request.Cwd, request.WorktreeRepo, request.ChatWorkspace)
	checkout := request.Cwd
	if project != "" && s.checkoutRoot != nil && project != s.canonicalPath(request.Cwd) {
		if root, err := s.checkoutRoot(ctx, request.Cwd); err == nil {
			checkout = root
		}
	}
	return func(ctx context.Context, call domain.ModelToolCall) (domain.NativePermissionEffect, error) {
		rules, err := s.effectiveRules(ctx, project)
		if err != nil || len(rules) == 0 {
			return "", err
		}
		sessionResources := s.resources(request.Cwd, request.Cwd, call)
		var repositoryResources []string
		for _, rule := range slices.Backward(rules) {
			resources := sessionResources
			if rule.Scope == "repository" && checkout != request.Cwd {
				if repositoryResources == nil {
					repositoryResources = s.resources(request.Cwd, checkout, call)
				}
				resources = repositoryResources
			}
			if slices.ContainsFunc(resources, func(value string) bool { return rule.Matches(call.Name, value) }) {
				return rule.Effect, nil
			}
		}
		return "", nil
	}
}

func (s *NativePermissionRules) effectiveRules(ctx context.Context, project string) ([]domain.NativePermissionRule, error) {
	rules, err := s.repo.ListNativePermissionRules(ctx, project)
	if err != nil || project == "" {
		return rules, err
	}
	file, err := s.repo.AppliedNativePermissionFile(ctx, project)
	if err != nil || file == nil {
		return rules, err
	}
	index := slices.IndexFunc(rules, func(rule domain.NativePermissionRule) bool { return rule.Scope == "project" })
	if index < 0 {
		index = len(rules)
	}
	for i := range file.Rules {
		file.Rules[i].Scope = "repository"
	}
	return slices.Insert(rules, index, file.Rules...), nil
}

func (s *NativePermissionRules) resources(cwd, anchor string, call domain.ModelToolCall) []string {
	var args struct {
		Path     string `json:"path"`
		FilePath string `json:"file_path"`
		Command  string `json:"command"`
		Pattern  string `json:"pattern"`
		Input    string `json:"input"`
	}
	if json.Unmarshal(call.Arguments, &args) != nil {
		return []string{string(call.Arguments)}
	}
	switch call.Name {
	case "bash":
		return []string{args.Command}
	case "find", "grep":
		return []string{args.Pattern}
	case "apply_patch":
		return s.patchResources(cwd, anchor, args.Input)
	case "read", "write", "edit", "ls", "read_image":
		return s.pathResources(cwd, anchor, args.Path)
	case "lsp":
		return s.pathResources(cwd, anchor, args.FilePath)
	default:
		if grant, valid := permissionGrant(call); valid {
			return []string{grant.args}
		}
		return []string{string(call.Arguments)}
	}
}

func (s *NativePermissionRules) pathResources(cwd, anchor, rawPath string) []string {
	value := filepath.Clean(rawPath)
	path := value
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	canonical := s.canonicalPath(path)
	resources := []string{filepath.ToSlash(path), filepath.ToSlash(canonical)}
	if cwd == anchor {
		resources = append(resources, filepath.ToSlash(value))
	}
	if relative, err := filepath.Rel(anchor, path); err == nil && filepath.IsLocal(relative) {
		resources = append(resources, filepath.ToSlash(relative))
	}
	if relative, err := filepath.Rel(s.canonicalPath(anchor), canonical); err == nil && filepath.IsLocal(relative) {
		resources = append(resources, filepath.ToSlash(relative))
	}
	slices.Sort(resources)
	return slices.Compact(resources)
}

func (s *NativePermissionRules) patchResources(cwd, anchor, input string) []string {
	var out []string
	for line := range strings.SplitSeq(input, "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, prefix := range []string{"*** Add File: ", "*** Update File: ", "*** Move to: ", "*** Delete File: "} {
			if rest, ok := strings.CutPrefix(line, prefix); ok {
				p := strings.TrimSpace(rest)
				if p != "" {
					out = append(out, s.pathResources(cwd, anchor, p)...)
				}
			}
		}
	}
	if len(out) == 0 {
		return []string{input}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *NativePermissionRules) canonicalPath(path string) string {
	if path == "" || s.resolvePath == nil {
		return filepath.Clean(path)
	}
	if canonical, err := s.resolvePath(path); err == nil {
		return canonical
	}
	// A write can create the leaf through an existing symlinked directory.
	if parent, err := s.resolvePath(filepath.Dir(path)); err == nil {
		return filepath.Join(parent, filepath.Base(path))
	}
	return filepath.Clean(path)
}

func validateNativePermissionRule(rule domain.NativePermissionRule) error {
	switch {
	case len(rule.Tool) == 0 || len(rule.Tool) > 128 || strings.ContainsAny(rule.Tool, " \t\r\n\x00"):
		return fmt.Errorf("%w: enter a tool name or pattern up to 128 characters", ErrNativePermissionRule)
	case strings.TrimSpace(rule.Resource) == "" || len(rule.Resource) > 8192 || strings.ContainsRune(rule.Resource, 0):
		return fmt.Errorf("%w: enter a resource up to 8192 bytes", ErrNativePermissionRule)
	case rule.Effect != domain.NativePermissionAllow && rule.Effect != domain.NativePermissionAsk && rule.Effect != domain.NativePermissionDeny:
		return fmt.Errorf("%w: choose Allow, Ask or Deny", ErrNativePermissionRule)
	case rule.Tool == "bash" && rule.Effect == domain.NativePermissionAllow && !rule.Literal && !domain.ValidBashAllowPattern(rule.Resource):
		return fmt.Errorf("%w: allowing bash with a pattern requires a concrete command prefix without shell operators", ErrNativePermissionRule)
	}
	return nil
}
