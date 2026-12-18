package nativetools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

// SkillService provides safe SKILL.md CRUD (scoped via os.OpenRoot) and
// personal enable/disable filtering for Native skills.
type SkillService struct {
	ExtraRoots []string
	UserRoot   string // ~/.agents/skills
	Prefs      extensions.SkillPrefRepo
}

func (s *SkillService) ListSkills(ctx context.Context, cwd string) ([]extensions.Skill, error) {
	skills, err := DiscoverSkills(cwd, s.ExtraRoots)
	if err != nil {
		return nil, err
	}
	var disabled map[string]bool
	if s.Prefs != nil {
		disabled, err = s.Prefs.DisabledSkills(ctx)
		if err != nil {
			return nil, err
		}
	}
	if skills == nil {
		skills = []extensions.Skill{}
	}
	for i := range skills {
		skills[i].Enabled = !disabled[skills[i].Name]
	}
	return skills, nil
}

// ListEnabledSkills returns only enabled skills for slash-command indexing and runtime prompts.
func (s *SkillService) ListEnabledSkills(ctx context.Context, cwd string) ([]extensions.Skill, error) {
	all, err := s.ListSkills(ctx, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]extensions.Skill, 0, len(all))
	for _, sk := range all {
		if sk.Enabled {
			out = append(out, sk)
		}
	}
	return out, nil
}

// EnabledCommands returns slash commands for all currently enabled skills.
func (s *SkillService) EnabledCommands(ctx context.Context, cwd string) ([]app.Command, error) {
	skills, err := s.ListEnabledSkills(ctx, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]app.Command, 0, len(skills))
	for _, sk := range skills {
		out = append(out, app.Command{
			Name:        sk.Name,
			Description: sk.Description,
			Insert:      "/" + sk.Name,
		})
	}
	return out, nil
}

// InstructionsWithSkills builds model instructions excluding personally disabled skills.
func (s *SkillService) InstructionsWithSkills(ctx context.Context, cwd string) (string, error) {
	var disabled map[string]bool
	if s.Prefs != nil {
		var err error
		disabled, err = s.Prefs.DisabledSkills(ctx)
		if err != nil {
			return "", err
		}
	}
	return instructionsWithSkillsFiltered(cwd, s.ExtraRoots, disabled)
}

// ChatInstructionsWithSkills builds standalone chat instructions excluding personally disabled skills.
func (s *SkillService) ChatInstructionsWithSkills(ctx context.Context, cwd string) (string, error) {
	var disabled map[string]bool
	if s.Prefs != nil {
		var err error
		disabled, err = s.Prefs.DisabledSkills(ctx)
		if err != nil {
			return "", err
		}
	}
	return workspaceInstructions(cwd, []string{cwd}, s.ExtraRoots, disabled)
}

func (s *SkillService) GetSkill(ctx context.Context, cwd, name string) (extensions.SkillDetail, error) {
	if err := validateSkillName(name); err != nil {
		return extensions.SkillDetail{}, err
	}
	skills, err := s.ListSkills(ctx, cwd)
	if err != nil {
		return extensions.SkillDetail{}, err
	}
	for _, sk := range skills {
		if sk.Name != name {
			continue
		}
		raw, err := readRawSkillFile(sk.Dir)
		if err != nil {
			return extensions.SkillDetail{}, err
		}
		_, _, body, ok := parseSkillContent(raw, filepath.Base(sk.Dir))
		if !ok {
			return extensions.SkillDetail{}, fmt.Errorf("%w: could not parse SKILL.md", extensions.ErrInvalidSkill)
		}
		return extensions.SkillDetail{Skill: sk, Content: raw, Body: body}, nil
	}
	return extensions.SkillDetail{}, extensions.ErrSkillNotFound
}

func (s *SkillService) SaveSkill(ctx context.Context, cwd string, in extensions.SkillWriteInput) (extensions.SkillDetail, error) {
	name := strings.TrimSpace(in.Name)
	if err := validateSkillName(name); err != nil {
		return extensions.SkillDetail{}, err
	}
	baseDir, err := s.writableRoot(cwd, in.Scope)
	if err != nil {
		return extensions.SkillDetail{}, err
	}
	desc := strings.TrimSpace(in.Description)
	if strings.ContainsRune(desc, 0) || !utf8.ValidString(desc) || len([]rune(desc)) > maxSkillDescriptionRunes {
		return extensions.SkillDetail{}, fmt.Errorf("%w: description must be valid UTF-8 up to %d characters", extensions.ErrInvalidSkill, maxSkillDescriptionRunes)
	}
	body := strings.ReplaceAll(in.Body, "\r\n", "\n")
	if strings.TrimSpace(body) == "" || strings.ContainsRune(body, 0) || !utf8.ValidString(body) {
		return extensions.SkillDetail{}, fmt.Errorf("%w: skill body must be non-empty valid UTF-8", extensions.ErrInvalidSkill)
	}
	content, err := renderSkillMarkdown(name, desc, body)
	if err != nil {
		return extensions.SkillDetail{}, err
	}
	if len(content) > maxSkillFileBytes {
		return extensions.SkillDetail{}, fmt.Errorf("%w: SKILL.md exceeds %d bytes", extensions.ErrInvalidSkill, maxSkillFileBytes)
	}
	// Round-trip verify frontmatter parses cleanly.
	if parsedName, _, _, ok := parseSkillContent(content, name); !ok || parsedName != name {
		return extensions.SkillDetail{}, fmt.Errorf("%w: generated SKILL.md failed frontmatter validation", extensions.ErrInvalidSkill)
	}

	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return extensions.SkillDetail{}, fmt.Errorf("create skills directory: %w", err)
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return extensions.SkillDetail{}, fmt.Errorf("open skills root: %w", err)
	}
	defer func() { _ = root.Close() }()

	if err := root.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return extensions.SkillDetail{}, fmt.Errorf("create skill directory: %w", err)
	}
	relPath := filepath.Join(name, "SKILL.md")
	f, err := root.OpenFile(relPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return extensions.SkillDetail{}, fmt.Errorf("write SKILL.md: %w", err)
	}
	_, werr := io.WriteString(f, content)
	cerr := f.Close()
	if werr != nil {
		return extensions.SkillDetail{}, werr
	}
	if cerr != nil {
		return extensions.SkillDetail{}, cerr
	}
	return s.GetSkill(ctx, cwd, name)
}

func (s *SkillService) DeleteSkill(_ context.Context, cwd, scope, name string) error {
	if err := validateSkillName(name); err != nil {
		return err
	}
	baseDir, err := s.writableRoot(cwd, scope)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return extensions.ErrSkillNotFound
		}
		return err
	}
	defer func() { _ = root.Close() }()

	relPath := filepath.Join(name, "SKILL.md")
	if err := root.Remove(relPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return extensions.ErrSkillNotFound
		}
		return err
	}
	_ = root.Remove(name) // Best-effort remove empty directory.
	return nil
}

func (s *SkillService) SetSkillEnabled(ctx context.Context, name string, enabled bool) error {
	if err := validateSkillName(name); err != nil {
		return err
	}
	if s.Prefs == nil {
		return fmt.Errorf("%w: skill preferences store is unavailable", extensions.ErrInvalidSkill)
	}
	return s.Prefs.SetSkillDisabled(ctx, name, !enabled)
}

func (s *SkillService) writableRoot(cwd, scope string) (string, error) {
	switch strings.TrimSpace(scope) {
	case "project":
		if strings.TrimSpace(cwd) == "" {
			return "", fmt.Errorf("%w: open a project session to manage project skills", extensions.ErrInvalidSkill)
		}
		return filepath.Join(cwd, ".agents", "skills"), nil
	case "user", "personal":
		root := strings.TrimSpace(s.UserRoot)
		if root == "" && len(s.ExtraRoots) > 0 {
			root = s.ExtraRoots[0]
		}
		if root == "" {
			return "", fmt.Errorf("%w: user skills root is not configured", extensions.ErrInvalidSkill)
		}
		return root, nil
	default:
		return "", fmt.Errorf("%w: scope must be project or user", extensions.ErrInvalidSkill)
	}
}

func validateSkillName(name string) error {
	if len(name) == 0 || len(name) > 64 || !skillNamePattern.MatchString(name) {
		return fmt.Errorf("%w: skill name must match ^[a-z0-9]+(-[a-z0-9]+)*$ (1..64 chars)", extensions.ErrInvalidSkill)
	}
	if reservedSkillNames[name] {
		return fmt.Errorf("%w: %q is a reserved command name", extensions.ErrInvalidSkill, name)
	}
	return nil
}

func renderSkillMarkdown(name, description, body string) (string, error) {
	fm := struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description,omitempty"`
	}{Name: name, Description: description}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&fm); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return "---\n" + buf.String() + "---\n\n" + strings.TrimLeft(body, "\n"), nil
}

func readRawSkillFile(skillDir string) (string, error) {
	root, err := os.OpenRoot(skillDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	f, err := root.OpenFile("SKILL.md", os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: SKILL.md is not a regular file", extensions.ErrInvalidSkill)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSkillFileBytes+1))
	if err != nil || len(data) > maxSkillFileBytes {
		return "", fmt.Errorf("%w: SKILL.md exceeds size limit", extensions.ErrInvalidSkill)
	}
	raw := string(data)
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: SKILL.md is not valid UTF-8", extensions.ErrInvalidSkill)
	}
	return raw, nil
}
