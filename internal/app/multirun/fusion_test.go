package multirun

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fusionGitTest struct {
	*multiRunGitTest
	refs     []string
	overAt   string
	snapshot error
	patch    error
}

func (g *fusionGitTest) SnapshotWorktree(_ context.Context, path, ref string) (string, error) {
	g.refs = append(g.refs, ref+":"+path)
	return fmt.Sprintf("snapshot-%d", len(g.refs)), g.snapshot
}

func (g *fusionGitTest) FusionPatch(_ context.Context, _, base, commit string, _ int) (string, bool, error) {
	return "patch " + base + ".." + commit, commit == g.overAt, g.patch
}

func TestFusionLaunchesSelectedJudgeWithCompletedReplies(t *testing.T) {
	for _, mode := range []string{"answers", "code"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			manager, _, bus, factory := newArchiveManager(t)
			factory.runtimes = []*fakeRuntime{newFakeRuntime("native-fusion")}
			git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "implementation.txt"}}}
			snapshotter := &fusionGitTest{multiRunGitTest: &multiRunGitTest{git: git}}
			worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: git, Root: "/trees"})
			repo := &multiRunMemory{groups: map[string]MultiRun{}}
			runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, worktrees, snapshotter, multiRunHistory{}, nil)
			group := MultiRun{ID: "comparison", Name: "Compare", Cwd: "/repo", Prompt: "Implement it"}
			if mode == "code" {
				group.Base = "pinned-original"
			}
			ids := make([]domain.SessionID, 0, 2)
			for i, model := range []string{"test:first", "test:second"} {
				source, err := runs.createRunSession(group.Cwd, group.Base, fmt.Sprintf("source-%d", i))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := manager.SetModel(ctx, source.ID, model, ""); err != nil {
					t.Fatal(err)
				}
				group.Runs = append(group.Runs, MultiRunEntry{Status: "launched", Model: model, SessionID: source.ID})
				ids = append(ids, source.ID)
			}
			if err := repo.SaveMultiRun(ctx, group); err != nil {
				t.Fatal(err)
			}
			in := FusionInput{Model: "test:second", Sources: ids, Instructions: "Compare maintenance effort"}
			fusion, err := runs.Fuse(ctx, group.ID, in)
			if err != nil || fusion.Status != "queued" {
				t.Fatalf("queued fusion %+v, %v", fusion, err)
			}
			eventually(t, "fusion launched", func() bool {
				saved, err := runs.Detail(ctx, group.ID)
				if err != nil {
					t.Fatal(err)
				}
				fusion = saved.Fusions[0]
				if fusion.Status == "failed" {
					t.Fatalf("fusion failed: %s", fusion.Error)
				}
				return fusion.Status == "launched"
			})
			if fusion.Mode != mode || fusion.Session == nil || fusion.Session.Model != in.Model || fusion.Session.Title != "Compare · Fusion" {
				t.Fatalf("unexpected fusion %+v", fusion)
			}
			var prompt string
			for _, event := range bus.snapshot() {
				if event.SessionID == fusion.SessionID && event.Item != nil && event.Item.Kind == domain.ItemUserMessage {
					prompt = event.Item.Text
				}
			}
			for _, required := range []string{group.Prompt, in.Instructions, "reply from " + string(ids[0]), "reply from " + string(ids[1])} {
				if !strings.Contains(prompt, required) {
					t.Fatalf("prompt missing %q: %s", required, prompt)
				}
			}
			if mode == "code" {
				wt := fusion.Session.Worktree
				if wt == nil || wt.Base != group.Base || !strings.Contains(wt.Branch, "fusion-") || len(snapshotter.refs) != 2 ||
					!strings.Contains(prompt, "patch pinned-original..snapshot-2") {
					t.Fatalf("wrong fusion worktree or prompt: %+v, refs %v, prompt %s", wt, snapshotter.refs, prompt)
				}
			} else if fusion.Session.Worktree != nil || len(snapshotter.refs) > 0 || !strings.Contains(prompt, "consolidated answer") {
				t.Fatalf("unexpected code fusion: %+v, refs %v, prompt %s", fusion, snapshotter.refs, prompt)
			}
		})
	}
}

func TestFusionRejectsForeignSourcesAndReportsMissingReply(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, nil, nil)
	group := MultiRun{ID: "comparison", Cwd: "/repo"}
	var ids []domain.SessionID
	for range 2 {
		session, err := manager.CreateSession(ctx, domain.AgentNative, group.Cwd)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, session.ID)
		group.Runs = append(group.Runs, MultiRunEntry{Status: "launched", SessionID: session.ID})
	}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	for _, selection := range [][]domain.SessionID{{ids[0]}, {ids[0], ids[0]}, {ids[0], "foreign"}} {
		_, err := runs.Fuse(ctx, group.ID, FusionInput{Model: "test:working", Sources: selection})
		if !errors.Is(err, ErrInvalidMultiRun) {
			t.Fatalf("selection %v: got %v", selection, err)
		}
	}
	for _, model := range []string{"test:working", "test:missing"} {
		fusion, err := runs.Fuse(ctx, group.ID, FusionInput{Model: model, Sources: ids})
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "fusion failure saved", func() bool {
			group, err = runs.Detail(ctx, group.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range group.Fusions {
				if entry.ID == fusion.ID && entry.Status == "failed" {
					if entry.SessionID != "" || !strings.Contains(entry.Error, map[string]string{
						"test:working": "needs a completed reply", "test:missing": "no longer available",
					}[model]) {
						t.Fatalf("unexpected failure %+v", entry)
					}
					return true
				}
			}
			return false
		})
	}
	if len(group.Fusions) != 2 {
		t.Fatalf("earlier fusion lost: %+v", group.Fusions)
	}
}

func TestFusionUsesPinnedCommitsWhenPatchesOverflow(t *testing.T) {
	git := &fusionGitTest{overAt: "snapshot-2"}
	runs := NewMultiRuns(context.Background(), nil, nil, nil, git, nil, nil)
	group := MultiRun{ID: "compare", Cwd: "/repo", Base: "original"}
	sources := []fusionSource{
		{Model: "first", worktree: &domain.Worktree{Path: "/trees/first"}},
		{Model: "second", worktree: &domain.Worktree{Path: "/trees/second"}},
	}
	if err := runs.snapshotFusion(group, "fusion", sources, 1024); err != nil {
		t.Fatal(err)
	}
	if len(git.refs) != 2 || git.refs[0] != "refs/chamber/fusion/compare/fusion/1:/trees/first" {
		t.Fatalf("unexpected refs %v", git.refs)
	}
	for _, source := range sources {
		if source.Commit == "" || source.Diff != "" {
			t.Fatalf("expected commit with no inline diff: %+v", source)
		}
	}
	if p, err := fusionPrompt("task", nil, "", group.Base, sources, 1024); err != nil || !strings.Contains(p, "git diff <baseCommit> <commit>") {
		t.Fatalf("expected fallback instructions: %q, %v", p, err)
	}
	if _, err := fusionPrompt("task", nil, "", group.Base, sources, 10); err == nil {
		t.Fatal("oversized prompt accepted")
	}
	git.snapshot = errors.New("snapshot error")
	if err := runs.snapshotFusion(group, "retry", sources, 0); !errors.Is(err, git.snapshot) {
		t.Fatalf("snapshot error lost: %v", err)
	}
	git.snapshot, git.patch = nil, errors.New("patch error")
	if err := runs.snapshotFusion(group, "patch-failure", sources, 1024); !errors.Is(err, git.patch) {
		t.Fatalf("patch error lost: %v", err)
	}
}

func TestFusionRecoversLaunchStateAfterRestart(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, nil, nil)
	group := MultiRun{
		ID: "persisted", Cwd: "/repo",
		Runs:    []MultiRunEntry{{Status: "launched", SessionID: "removed"}, {Status: "launched", SessionID: "other"}},
		Fusions: []FusionEntry{{ID: "pending", MultiRunEntry: MultiRunEntry{Status: "queued"}}},
	}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	state, err := runs.Detail(ctx, group.ID)
	if err != nil || state.Runs[0].Status != "removed" || state.Runs[0].Ready ||
		state.Fusions[0].Status != "failed" || !strings.Contains(state.Fusions[0].Error, "interrupted") {
		t.Fatalf("restored state %+v, %v", state, err)
	}
	if _, err := runs.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.Detail(ctx, "missing"); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("unknown details: %v", err)
	}
	in := FusionInput{Model: "test:working", Sources: []domain.SessionID{"removed", "other"}}
	if _, err := runs.Fuse(ctx, "missing", in); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("unknown group: %v", err)
	}
	if err := runs.saveFusion("missing", group.Fusions[0]); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("save to unknown group: %v", err)
	}
	if err := runs.saveFusion(group.ID, FusionEntry{ID: "missing"}); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("save to unknown fusion: %v", err)
	}
	runs.active[group.ID] = true
	if _, err := runs.Fuse(ctx, group.ID, in); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("accepted a group still launching: %v", err)
	}
	runs.finish(group.ID)
	in.Instructions = strings.Repeat("x", 32001)
	if _, err := runs.Fuse(ctx, group.ID, in); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("accepted oversized instructions: %v", err)
	}
	in.Instructions = ""
	repo.saveErr = errors.New("store unavailable")
	if _, err := runs.Fuse(ctx, group.ID, in); !errors.Is(err, repo.saveErr) {
		t.Fatalf("lost storage failure: %v", err)
	}
}

func TestMultiRunRejectsInvalidLaunchBeforeCreatingSessions(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	repo := &multiRunMemory{groups: map[string]MultiRun{}, saveErr: errors.New("store unavailable")}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, nil, nil)
	valid := func() MultiRunInput {
		return MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "Task", Models: []string{"one", "two"}}
	}
	for _, invalid := range []func(*MultiRunInput){
		func(in *MultiRunInput) { in.Name = "\nbad\nname" },
		func(in *MultiRunInput) { in.Models = []string{"one"} },
		func(in *MultiRunInput) { in.Isolate = true },
	} {
		in := valid()
		invalid(&in)
		if _, err := runs.Start(ctx, in); !errors.Is(err, ErrInvalidMultiRun) {
			t.Fatalf("invalid launch %+v: %v", in, err)
		}
	}
	in := valid()
	in.Cwd = "relative"
	if _, err := runs.Start(ctx, in); err == nil {
		t.Fatal("relative working directory accepted")
	}
	if _, err := runs.Start(ctx, valid()); !errors.Is(err, repo.saveErr) || len(runs.active) != 0 {
		t.Fatalf("failed save left an active launch: %v, %v", err, runs.active)
	}
	if got := multiRunText("abcёdef", 4); got != "abc…" {
		t.Fatalf("cut into a multibyte rune: %q", got)
	}
}
