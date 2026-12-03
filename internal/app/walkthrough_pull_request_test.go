package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type walkthroughPullRequestGit struct{ pullRequestGitStub }

func (walkthroughPullRequestGit) ParsePullRequestPatch(_ context.Context, _ string, patch string) ([]PullRequestFile, error) {
	return []PullRequestFile{{Path: "src.go", Diff: patch}}, nil
}

func TestWalkthroughPullRequestUsesTheSelectedRevisionAndKeepsSourcesSeparate(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/service/pull/17"
	const otherURL = "https://github.com/acme/service/pull/18"
	git := &walkthroughPullRequestGit{pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}}
	head, contents := strings.Repeat("a", 40), "first hosted change"
	pulls := NewPullRequests(m, git, pullRequestReaderFunc(func(context.Context, string, PullRequestRef) (PullRequestMetadata, string, error) {
		return PullRequestMetadata{Base: strings.Repeat("0", 40), Head: head, ChangedFiles: 1},
			"diff --git a/src.go b/src.go\n--- a/src.go\n+++ b/src.go\n@@ -1 +1 @@\n-before\n+" + contents + "\n", nil
	}))
	selection := func(url string) WalkthroughTarget {
		t.Helper()
		preview, err := pulls.Preview(ctx, session.ID, url)
		if err != nil {
			t.Fatal(err)
		}
		return WalkthroughTarget{Scope: ChangePullRequest, PullRequest: &PullRequestSelection{URL: url, Snapshot: preview.Snapshot}}
	}
	seen := make(chan domain.ModelRequest, 2)
	model := nativeModelFunc(func(_ context.Context, request domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		seen <- request
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"steps":[{"title":"Hosted change","explanation":"Read this first","hunks":[1]}]}`}}, nil
	})
	w := NewWalkthroughs(ctx, NewWorktrees(WorktreesConfig{Sessions: m}), model, nil, nil).WithPullRequests(pulls)
	first := selection(url)
	if state, err := w.Start(ctx, session.ID, first, WalkthroughChoice{}); err != nil || state.Status != "running" {
		t.Fatalf("start %+v, %v", state, err)
	}
	eventually(t, "hosted walkthrough ready", func() bool {
		state, err := w.Status(ctx, session.ID, first, WalkthroughView{}, true)
		return err == nil && state.Status == "ready" && state.PullRequest != nil && state.PullRequest.Head == head
	})
	if request := <-seen; !strings.Contains(request.Messages[0].Text, "+first hosted change") || len(request.Tools) != 0 {
		t.Fatalf("unexpected prompt %+v", request)
	}
	for _, target := range []WalkthroughTarget{selection(otherURL), {Scope: ChangeSession}} {
		if state, err := w.Status(ctx, session.ID, target, WalkthroughView{}, true); err != nil || state.Status != "idle" {
			t.Fatalf("other source %+v: %+v, %v", target, state, err)
		}
	}
	head = strings.Repeat("c", 40)
	equivalent := selection(url)
	state, err := w.Start(ctx, session.ID, equivalent, WalkthroughChoice{})
	if err != nil || state.Status != "ready" || state.Stale || state.CurrentPullRequest == nil || state.CurrentPullRequest.Head != head {
		t.Fatalf("equivalent hosted diff should reuse the walkthrough at the new revision: %+v, %v", state, err)
	}
	head, contents = strings.Repeat("b", 40), "second hosted change"
	if _, err := w.Start(ctx, session.ID, first, WalkthroughChoice{}); !errors.Is(err, ErrPullRequestChanged) {
		t.Fatalf("stale preview launched: %v", err)
	}
	state, err = w.Status(ctx, session.ID, selection(url), WalkthroughView{}, true)
	if err != nil || !state.Stale || len(state.Steps) != 1 || !state.Steps[0].Outdated ||
		state.PullRequest == nil || state.PullRequest.Head != strings.Repeat("a", 40) ||
		state.CurrentPullRequest == nil || state.CurrentPullRequest.Head != head || len(state.UncoveredHunks) != 1 {
		t.Fatalf("changed hosted diff %+v, %v", state, err)
	}
	select {
	case <-seen:
		t.Fatal("verification or stale start paid for another model call")
	default:
	}
}
