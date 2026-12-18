package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/multirun"
)

func TestMultiRunMembershipIncludesOlderRunsAndFusionUntilKept(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "membership.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := store.MultiRuns()
	group := multirun.MultiRun{
		ID: "older", Name: "Compare", Cwd: "/project",
		Runs:    []multirun.MultiRunEntry{{SessionID: "member"}, {SessionID: "other"}, {Model: "pending"}},
		Fusions: []multirun.FusionEntry{{MultiRunEntry: multirun.MultiRunEntry{SessionID: "fusion"}}},
	}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	for i := range 61 {
		if err := repo.SaveMultiRun(ctx, multirun.MultiRun{ID: fmt.Sprintf("recent-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	membership, err := repo.MultiRunMembership(ctx)
	want := multirun.MultiRunMembership{ID: group.ID, Name: group.Name, Cwd: group.Cwd}
	if err != nil || len(membership) != 3 || membership["member"] != want || membership["fusion"] != want {
		t.Fatalf("membership %+v, %v", membership, err)
	}
	group.KeptSessionID = "member"
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if membership, err = repo.MultiRunMembership(ctx); err != nil || len(membership) != 0 {
		t.Fatalf("kept group membership %+v, %v", membership, err)
	}
}

func TestMultiRunGroupPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "multi-run.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	group := multirun.MultiRun{ID: "first", Name: "Compare", Prompt: "Original task", Runs: []multirun.MultiRunEntry{{Model: "provider/model", Status: "queued"}}}
	if err := store.MultiRuns().SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	variants := multirun.MultiRun{ID: "variants", Name: "Compare variants", Prompts: []string{"First task", "Second task"}, Runs: []multirun.MultiRunEntry{
		{Model: "provider/model", Variant: 1, Status: "launched", SessionID: "a"},
		{Model: "provider/model", Variant: 2, Status: "launched", SessionID: "b"},
	}}
	if err := store.MultiRuns().SaveMultiRun(ctx, variants); err != nil {
		t.Fatal(err)
	}
	group.Runs[0].Status, group.Runs[0].SessionID = "launched", "member"
	group.PromptImages = []string{"first.png", "second.jpg"}
	group.ImageSource = "member"
	group.OfficeSource = "member"
	if err := store.MultiRuns().SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	saved, err := store.MultiRuns().GetMultiRun(ctx, group.ID)
	if err != nil || len(saved.Runs) != 1 || saved.Runs[0].SessionID != "member" ||
		saved.Prompt != group.Prompt || len(saved.Prompts) != 0 || !slices.Equal(saved.PromptImages, group.PromptImages) ||
		saved.ImageSource != group.ImageSource || saved.OfficeSource != group.OfficeSource {
		t.Fatalf("saved group %+v, %v", saved, err)
	}
	saved, err = store.MultiRuns().GetMultiRun(ctx, variants.ID)
	if err != nil || !slices.Equal(saved.Prompts, variants.Prompts) || len(saved.Runs) != 2 || saved.Runs[1].Variant != 2 || saved.Runs[1].SessionID != "b" {
		t.Fatalf("saved variants %+v, %v", saved, err)
	}
	groups, err := store.MultiRuns().ListMultiRuns(ctx)
	if err != nil || len(groups) != 2 || groups[0].Name != "Compare variants" || groups[1].Name != "Compare" ||
		len(groups[0].Prompts) != 0 || groups[1].Prompt != "" || len(groups[1].PromptImages) != 0 ||
		groups[1].ImageSource != "" || groups[1].OfficeSource != "" {
		t.Fatalf("list %+v, %v", groups, err)
	}
	id, err := store.MultiRuns().ActiveMultiRunForSession(ctx, "member")
	if err != nil || id != group.ID {
		t.Fatalf("active group = %q, %v", id, err)
	}
	group.KeptSessionID = "member"
	if err := store.MultiRuns().SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	id, err = store.MultiRuns().ActiveMultiRunForSession(ctx, "member")
	if err != nil || id != "" {
		t.Fatalf("kept group = %q, %v", id, err)
	}
}
