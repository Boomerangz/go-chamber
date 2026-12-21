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
	"github.com/igorzygin/go-chamber/internal/domain"
	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

// SkillService provides safe SKILL.md CRUD (scoped via os.OpenRoot) and
// layered (personal -> project -> session) enable/disable filtering for Native skills.
type SkillService struct {
	ExtraRoots       []string
	UserRoot         string // ~/.agents/skills
	Prefs            extensions.SkillPrefRepo
	SessionOverrides func(ctx context.Context, id domain.SessionID) (map[string]bool, error)
	OnChange         func(domain.SessionID)
}

func (s *SkillService) ListSkills(ctx context.Context, cwd string) ([]extensions.Skill, error) {
	return s.ListSkillsForProject(ctx, cwd, cwd)
}

// ListSkillsForProject discovers skills in cwd and resolves personal + project enablement.
func (s *SkillService) ListSkillsForProject(ctx context.Context, cwd, project string) ([]extensions.Skill, error) {
	skills, err := DiscoverSkills(cwd, s.ExtraRoots)
	if err != nil {
		return nil, err
	}
	personalDisabled, projectPrefs, err := s.loadPrefs(ctx, project)
	if err != nil {
		return nil, err
	}
	if skills == nil {
		skills = []extensions.Skill{}
	}
	for i := range skills {
		name := skills[i].Name
		personalOn := !personalDisabled[name]
		skills[i].PersonalEnabled = &personalOn
		eff := personalOn
		if projVal, ok := projectPrefs[name]; ok {
			v := projVal
			skills[i].ProjectOverride = &v
			eff = projVal
		}
		skills[i].Enabled = eff
	}
	return skills, nil
}

func (s *SkillService) loadPrefs(ctx context.Context, project string) (map[string]bool, map[string]bool, error) {
	var personalDisabled map[string]bool
	var projectPrefs map[string]bool
	if s.Prefs != nil {
		var err error
		personalDisabled, err = s.Prefs.DisabledSkills(ctx)
		if err != nil {
			return nil, nil, err
		}
		if project != "" {
			if scoped, ok := s.Prefs.(extensions.ScopedSkillPrefRepo); ok {
				projectPrefs, err = scoped.ProjectSkillPrefs(ctx, project)
				if err != nil {
					return nil, nil, err
				}
			}
		}
	}
	return personalDisabled, projectPrefs, nil
}

// EffectiveDisabled computes the effective disabled skill set for a project and optional session.
func (s *SkillService) EffectiveDisabled(ctx context.Context, sessionID domain.SessionID, project string) (map[string]bool, error) {
	personalDisabled, projectPrefs, err := s.loadPrefs(ctx, project)
	if err != nil {
		return nil, err
	}
	disabled := make(map[string]bool, len(personalDisabled))
	for name, off := range personalDisabled {
		if off {
			disabled[name] = true
		}
	}
	for name, enabled := range projectPrefs {
		if enabled {
			delete(disabled, name)
		} else {
			disabled[name] = true
		}
	}
	if sessionID != "" && s.SessionOverrides != nil {
		sessOv, err := s.SessionOverrides(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		for name, enabled := range sessOv {
			if enabled {
				delete(disabled, name)
			} else {
				disabled[name] = true
			}
		}
	}
	return disabled, nil
}

// ListEnabledSkills returns only enabled skills for slash-command indexing and runtime prompts.
func (s *SkillService) ListEnabledSkills(ctx context.Context, cwd string) ([]extensions.Skill, error) {
	return s.ListEnabledSkillsForSession(ctx, "", cwd, cwd)
}

// ListEnabledSkillsForSession returns skills enabled after applying personal, project, and session overrides.
func (s *SkillService) ListEnabledSkillsForSession(ctx context.Context, sessionID domain.SessionID, cwd, project string) ([]extensions.Skill, error) {
	all, err := s.ListSkillsForProject(ctx, cwd, project)
	if err != nil {
		return nil, err
	}
	disabled, err := s.EffectiveDisabled(ctx, sessionID, project)
	if err != nil {
		return nil, err
	}
	out := make([]extensions.Skill, 0, len(all))
	for _, sk := range all {
		if !disabled[sk.Name] {
			sk.Enabled = true
			out = append(out, sk)
		}
	}
	return out, nil
}

// EnabledCommands returns slash commands for all currently enabled skills.
func (s *SkillService) EnabledCommands(ctx context.Context, cwd string) ([]app.Command, error) {
	return s.EnabledCommandsForSession(ctx, "", cwd, cwd)
}

// EnabledCommandsForSession returns slash commands for skills enabled in a specific session.
func (s *SkillService) EnabledCommandsForSession(ctx context.Context, sessionID domain.SessionID, cwd, project string) ([]app.Command, error) {
	skills, err := s.ListEnabledSkillsForSession(ctx, sessionID, cwd, project)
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
	return s.InstructionsWithSkillsForSession(ctx, "", cwd, cwd)
}

// InstructionsWithSkillsForSession builds model instructions with personal, project, and session skill filters.
func (s *SkillService) InstructionsWithSkillsForSession(ctx context.Context, sessionID domain.SessionID, cwd, project string) (string, error) {
	disabled, err := s.EffectiveDisabled(ctx, sessionID, project)
	if err != nil {
		return "", err
	}
	return instructionsWithSkillsFiltered(cwd, s.ExtraRoots, disabled)
}

// ChatInstructionsWithSkills builds standalone chat instructions excluding personally disabled skills.
func (s *SkillService) ChatInstructionsWithSkills(ctx context.Context, cwd string) (string, error) {
	return s.ChatInstructionsWithSkillsForSession(ctx, "", cwd)
}

// ChatInstructionsWithSkillsForSession builds standalone chat instructions with personal and session skill filters.
func (s *SkillService) ChatInstructionsWithSkillsForSession(ctx context.Context, sessionID domain.SessionID, cwd string) (string, error) {
	disabled, err := s.EffectiveDisabled(ctx, sessionID, "")
	if err != nil {
		return "", err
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
	if err := s.Prefs.SetSkillDisabled(ctx, name, !enabled); err != nil {
		return err
	}
	if s.OnChange != nil {
		s.OnChange("")
	}
	return nil
}

func (s *SkillService) SetProjectSkillEnabled(ctx context.Context, project, name string, enabled *bool) error {
	if err := validateSkillName(name); err != nil {
		return err
	}
	if strings.TrimSpace(project) == "" {
		return fmt.Errorf("%w: open a project session to configure project skill overrides", extensions.ErrInvalidSkill)
	}
	scoped, ok := s.Prefs.(extensions.ScopedSkillPrefRepo)
	if !ok {
		return fmt.Errorf("%w: project skill preferences store is unavailable", extensions.ErrInvalidSkill)
	}
	if err := scoped.SetProjectSkillPref(ctx, project, name, enabled); err != nil {
		return err
	}
	if s.OnChange != nil {
		s.OnChange("")
	}
	return nil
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
