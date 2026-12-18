package apptest

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// AgentPresetRepoContract verifies an extensions.AgentPresetRepo implementation.
// newRepo must return an empty repository.
func AgentPresetRepoContract(t *testing.T, newRepo func(t *testing.T) extensions.AgentPresetRepo) {
	ctx := context.Background()
	preset := domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative, Instructions: "Review.",
		ToolSets: []string{"read-only"},
		Commands: []domain.PresetCommand{{Name: "explain", Prompt: "Explain $ARGUMENTS"}},
		Hooks:    []domain.PresetHook{{Name: "guard", Event: domain.HookToolBefore, Command: "/bin/echo"}},
	}
	t.Run("save get list and delete by project", func(t *testing.T) {
		repo := newRepo(t)
		if err := repo.SaveAgentPreset(ctx, "", preset); err != nil {
			t.Fatal(err)
		}
		personal, err := repo.ListAgentPresets(ctx, "")
		if err != nil || len(personal) != 1 || personal[0].ID != "custom" || personal[0].Instructions != "Review." {
			t.Fatalf("personal = %+v, %v", personal, err)
		}
		if project, err := repo.ListAgentPresets(ctx, "/project"); err != nil || len(project) != 0 {
			t.Fatalf("project = %+v, %v", project, err)
		}
		preset.Instructions = "Changed"
		if err := repo.SaveAgentPreset(ctx, "/project", preset); err != nil {
			t.Fatal(err)
		}
		project, err := repo.ListAgentPresets(ctx, "/project")
		if err != nil || len(project) != 1 || project[0].Instructions != "Changed" {
			t.Fatalf("project after save = %+v, %v", project, err)
		}
		personal, err = repo.ListAgentPresets(ctx, "")
		if err != nil || len(personal) != 1 || personal[0].Instructions != "Review." {
			t.Fatalf("personal changed unexpectedly = %+v, %v", personal, err)
		}
		if err := repo.DeleteAgentPreset(ctx, "/project", "custom"); err != nil {
			t.Fatal(err)
		}
		if err := repo.DeleteAgentPreset(ctx, "/project", "custom"); !errors.Is(err, app.ErrPresetNotFound) {
			t.Fatalf("second delete err = %v", err)
		}
		project, err = repo.ListAgentPresets(ctx, "/project")
		if err != nil || len(project) != 0 {
			t.Fatalf("project after delete = %+v, %v", project, err)
		}
	})
}
