package nativetools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
)

type memSkillPrefs struct {
	disabled map[string]bool
}

func (m *memSkillPrefs) DisabledSkills(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range m.disabled {
		if v {
			out[k] = true
		}
	}
	return out, nil
}
func (m *memSkillPrefs) SetSkillDisabled(_ context.Context, name string, disabled bool) error {
	if m.disabled == nil {
		m.disabled = map[string]bool{}
	}
	if disabled {
		m.disabled[name] = true
	} else {
		delete(m.disabled, name)
	}
	return nil
}

func TestSkillServiceCRUDToggleAndOpenRootSafety(t *testing.T) {
	ctx := t.Context()
	cwd := t.TempDir()
	userRoot := filepath.Join(t.TempDir(), ".agents", "skills")
	prefs := &memSkillPrefs{}
	svc := &SkillService{ExtraRoots: []string{userRoot}, UserRoot: userRoot, Prefs: prefs}

	// Reject invalid names / reserved names / path traversal
	for _, bad := range []extensions.SkillWriteInput{
		{Scope: "project", Name: "../escape", Body: "x"},
		{Scope: "project", Name: "goal", Body: "x"},
		{Scope: "project", Name: "Bad_Name", Body: "x"},
		{Scope: "other", Name: "good-skill", Body: "x"},
		{Scope: "project", Name: "good-skill", Body: "   "},
	} {
		if _, err := svc.SaveSkill(ctx, cwd, bad); !errors.Is(err, extensions.ErrInvalidSkill) {
			t.Errorf("SaveSkill(%+v) err = %v, want ErrInvalidSkill", bad, err)
		}
	}

	// Save project skill
	detail, err := svc.SaveSkill(ctx, cwd, extensions.SkillWriteInput{
		Scope:       "project",
		Name:        "deploy-check",
		Description: "Verify deployment readiness",
		Body:        "1. Run tests\n2. Check migrations\n",
	})
	if err != nil {
		t.Fatalf("SaveSkill project: %v", err)
	}
	if detail.Skill.Name != "deploy-check" || detail.Skill.Scope != "project" || !detail.Skill.Enabled || !detail.Skill.Editable {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if !strings.Contains(detail.Content, "name: deploy-check") || !strings.Contains(detail.Body, "Run tests") {
		t.Fatalf("unexpected content/body: %q / %q", detail.Content, detail.Body)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".agents", "skills", "deploy-check", "SKILL.md")); err != nil {
		t.Fatalf("SKILL.md not created on disk: %v", err)
	}

	// Toggle disable hides from ListEnabledSkills but keeps in ListSkills
	if err := svc.SetSkillEnabled(ctx, "deploy-check", false); err != nil {
		t.Fatal(err)
	}
	all, err := svc.ListSkills(ctx, cwd)
	if err != nil || len(all) != 1 || all[0].Enabled {
		t.Fatalf("ListSkills after disable = (%+v, %v)", all, err)
	}
	enabled, err := svc.ListEnabledSkills(ctx, cwd)
	if err != nil || len(enabled) != 0 {
		t.Fatalf("ListEnabledSkills after disable = (%+v, %v)", enabled, err)
	}
	instrDisabled, err := svc.InstructionsWithSkills(ctx, cwd)
	if err != nil || strings.Contains(instrDisabled, "/deploy-check") {
		t.Fatalf("disabled skill leaked into model instructions: %v", err)
	}
	chatInstrDisabled, err := svc.ChatInstructionsWithSkills(ctx, cwd)
	if err != nil || strings.Contains(chatInstrDisabled, "/deploy-check") {
		t.Fatalf("disabled skill leaked into chat instructions: %v", err)
	}
	if err := svc.SetSkillEnabled(ctx, "deploy-check", true); err != nil {
		t.Fatal(err)
	}
	instrEnabled, err := svc.InstructionsWithSkills(ctx, cwd)
	if err != nil || !strings.Contains(instrEnabled, "/deploy-check") {
		t.Fatalf("enabled skill missing from model instructions: %v", err)
	}

	// User skill creation and deletion
	if _, err := svc.SaveSkill(ctx, cwd, extensions.SkillWriteInput{
		Scope: "user", Name: "personal-note", Description: "Mine", Body: "Keep notes crisp.\n",
	}); err != nil {
		t.Fatalf("SaveSkill user: %v", err)
	}
	if err := svc.DeleteSkill(ctx, cwd, "project", "deploy-check"); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
	if _, err := svc.GetSkill(ctx, cwd, "deploy-check"); !errors.Is(err, extensions.ErrSkillNotFound) {
		t.Fatalf("GetSkill after delete err = %v", err)
	}
	if err := svc.DeleteSkill(ctx, cwd, "project", "deploy-check"); !errors.Is(err, extensions.ErrSkillNotFound) {
		t.Fatalf("second DeleteSkill err = %v", err)
	}
}
