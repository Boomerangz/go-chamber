package nativetools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type memScopedSkillPrefs struct {
	personal map[string]bool
	project  map[string]map[string]bool
}

func (m *memScopedSkillPrefs) DisabledSkills(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range m.personal {
		if v {
			out[k] = true
		}
	}
	return out, nil
}

func (m *memScopedSkillPrefs) SetSkillDisabled(_ context.Context, name string, disabled bool) error {
	if m.personal == nil {
		m.personal = map[string]bool{}
	}
	if disabled {
		m.personal[name] = true
	} else {
		delete(m.personal, name)
	}
	return nil
}

func (m *memScopedSkillPrefs) ProjectSkillPrefs(_ context.Context, project string) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range m.project[project] {
		out[k] = v
	}
	return out, nil
}

func (m *memScopedSkillPrefs) SetProjectSkillPref(_ context.Context, project, name string, enabled *bool) error {
	if m.project == nil {
		m.project = map[string]map[string]bool{}
	}
	if m.project[project] == nil {
		m.project[project] = map[string]bool{}
	}
	if enabled == nil {
		delete(m.project[project], name)
	} else {
		m.project[project][name] = *enabled
	}
	return nil
}

func TestSkillServiceThreeLevelPrecedence(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	userRoot := t.TempDir()
	for _, spec := range [][2]string{
		{filepath.Join(cwd, ".agents", "skills", "alpha", "SKILL.md"), "---\nname: alpha\ndescription: Alpha skill\n---\nDo alpha.\n"},
		{filepath.Join(userRoot, "beta", "SKILL.md"), "---\nname: beta\ndescription: Beta skill\n---\nDo beta.\n"},
	} {
		if err := os.MkdirAll(filepath.Dir(spec[0]), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(spec[0], []byte(spec[1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	prefs := &memScopedSkillPrefs{}
	sessOverrides := map[domain.SessionID]map[string]bool{}
	svc := &SkillService{
		ExtraRoots: []string{userRoot},
		UserRoot:   userRoot,
		Prefs:      prefs,
		SessionOverrides: func(_ context.Context, id domain.SessionID) (map[string]bool, error) {
			return sessOverrides[id], nil
		},
	}

	// Disable beta personally, then re-enable it for the project.
	if err := svc.SetSkillEnabled(ctx, "beta", false); err != nil {
		t.Fatal(err)
	}
	yes := true
	if err := svc.SetProjectSkillEnabled(ctx, cwd, "beta", &yes); err != nil {
		t.Fatal(err)
	}
	skills, err := svc.ListSkillsForProject(ctx, cwd, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || !skills[0].Enabled || !skills[1].Enabled {
		t.Fatalf("ListSkillsForProject = %+v", skills)
	}
	if skills[1].PersonalEnabled == nil || *skills[1].PersonalEnabled || skills[1].ProjectOverride == nil || !*skills[1].ProjectOverride {
		t.Fatalf("beta provenance = %+v", skills[1])
	}

	// Session override disables alpha and beta in s1.
	sessOverrides["s1"] = map[string]bool{"alpha": false}
	cmds, err := svc.EnabledCommandsForSession(ctx, "s1", cwd, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 1 || cmds[0].Name != "beta" {
		t.Fatalf("EnabledCommandsForSession = %+v", cmds)
	}
	instr, err := svc.InstructionsWithSkillsForSession(ctx, "s1", cwd, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(instr, "alpha") || !strings.Contains(instr, "beta") {
		t.Fatalf("unexpected instructions: %s", instr)
	}
}
