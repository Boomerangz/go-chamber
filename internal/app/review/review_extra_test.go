package review

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type stubPRResolver struct {
	preview app.PullRequestPreview
	err     error
}

func (s stubPRResolver) Preview(context.Context, domain.SessionID, string) (app.PullRequestPreview, error) {
	return s.preview, s.err
}
func (s stubPRResolver) Selected(context.Context, domain.SessionID, app.PullRequestSelection) (app.PullRequestPreview, error) {
	return s.preview, s.err
}

type autoReviewLinksRepo struct {
	links     []app.NativeReviewLink
	autoState map[domain.SessionID]app.NativeAutoReview
}

func (r *autoReviewLinksRepo) SaveNativeReview(_ context.Context, link app.NativeReviewLink) error {
	r.links = append(r.links, link)
	return nil
}
func (r *autoReviewLinksRepo) NativeReviewsFor(_ context.Context, id domain.SessionID) ([]app.NativeReviewLink, error) {
	var out []app.NativeReviewLink
	for _, l := range r.links {
		if l.SourceID == id || l.ReviewID == id {
			out = append(out, l)
		}
	}
	return out, nil
}
func (r *autoReviewLinksRepo) SaveNativeAutoReview(_ context.Context, id domain.SessionID, state app.NativeAutoReview) error {
	if r.autoState == nil {
		r.autoState = map[domain.SessionID]app.NativeAutoReview{}
	}
	r.autoState[id] = state
	return nil
}

func TestNativeReviewsPreviewLinksAndAutoReviewRound(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	links := &autoReviewLinksRepo{}
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:rev"}}, links)

	// PreviewPullRequest without resolver fails cleanly.
	if _, err := r.PreviewPullRequest(ctx, source.ID, "https://github.com/a/b/pull/1"); !errors.Is(err, app.ErrPullRequestUnavailable) {
		t.Fatalf("nil resolver err = %v", err)
	}
	r.WithPullRequests(stubPRResolver{preview: app.PullRequestPreview{Snapshot: "snap1"}})
	if prev, err := r.PreviewPullRequest(ctx, source.ID, "https://github.com/a/b/pull/1"); err != nil || prev.Snapshot != "snap1" {
		t.Fatalf("PreviewPullRequest = %+v, %v", prev, err)
	}

	// StopAutoReview on unknown review returns ErrAutoReviewNotFound.
	if err := r.StopAutoReview(ctx, source.ID, "missing"); !errors.Is(err, ErrAutoReviewNotFound) {
		t.Fatalf("StopAutoReview missing = %v", err)
	}

	// Start an auto-review where the reviewer immediately approves in round 1.
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "Clean diff.\nReview verdict: APPROVED"}}, nil
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	res, err := r.Start(ctx, source.ID, NativeReviewInput{
		Scope: app.ChangeStaged,
		Model: "router:rev",
		Auto:  true,
	})
	if err != nil || res.Session.ID == "" {
		t.Fatalf("Start auto-review = %+v, %v", res, err)
	}
	eventually(t, "auto-review approved", func() bool {
		r.autoMu.Lock()
		_, running := r.autoRuns[res.Session.ID]
		r.autoMu.Unlock()
		return !running
	})
	if st := links.autoState[res.Session.ID]; st.Status != app.AutoReviewApproved {
		t.Fatalf("auto-review status = %+v, want approved", st)
	}
	gotLinks, err := r.Links(ctx, source.ID)
	if err != nil || len(gotLinks) != 1 || gotLinks[0].ReviewID != res.Session.ID || gotLinks[0].SourceID != source.ID {
		t.Fatalf("Links = %+v, %v", gotLinks, err)
	}
}

func TestNativeReviewsTwoRoundAutoReviewPRAndStop(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)

	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	links := &autoReviewLinksRepo{}
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:rev"}}, links)
	r.WithPullRequests(stubPRResolver{preview: app.PullRequestPreview{
		PullRequestSubject: app.PullRequestSubject{
			PullRequestRef: app.PullRequestRef{Host: "github.com", Repository: "acme/x", Number: 5, URL: "https://github.com/acme/x/pull/5"},
		},
		Snapshot: "snap-pr",
		Root:     "/repo",
		Files:    []app.PullRequestFile{{Path: "a.go", Diff: "+hi"}},
	}})

	// Auto-review on PR is rejected.
	if _, err := r.Start(ctx, source.ID, NativeReviewInput{
		Model:       "router:rev",
		Auto:        true,
		PullRequest: &app.PullRequestSelection{URL: "https://github.com/acme/x/pull/5", Snapshot: "snap-pr"},
	}); !errors.Is(err, app.ErrInvalidNativeReview) {
		t.Fatalf("PR auto-review err = %v", err)
	}

	// Non-auto PR review succeeds and sets subject title.
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "PR review done"}}, nil
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	prRes, err := r.Start(ctx, source.ID, NativeReviewInput{
		Model:       "router:rev",
		PullRequest: &app.PullRequestSelection{URL: "https://github.com/acme/x/pull/5", Snapshot: "snap-pr"},
	})
	if err != nil || prRes.Session.ID == "" {
		t.Fatalf("PR review Start = %+v, %v", prRes, err)
	}
	eventually(t, "pr review idle", func() bool {
		s, err := m.GetSession(ctx, prRes.Session.ID)
		return err == nil && s.Status == domain.StatusIdle
	})

	// Two-round auto-review: CHANGES_REQUESTED -> UPDATED -> APPROVED.
	var callNum atomic.Int32
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			switch callNum.Add(1) {
			case 1:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Fix error handling.\nReview verdict: CHANGES_REQUESTED"}}, nil
			case 2:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Fixed.\nImplementation verdict: UPDATED"}}, nil
			default:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "All good.\nReview verdict: APPROVED"}}, nil
			}
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	res, err := r.Start(ctx, source.ID, NativeReviewInput{
		Scope: app.ChangeSession,
		Model: "router:rev",
		Auto:  true,
	})
	if err != nil {
		t.Fatalf("Start 2-round auto-review = %v", err)
	}
	eventually(t, "2-round auto-review finished", func() bool {
		r.autoMu.Lock()
		_, running := r.autoRuns[res.Session.ID]
		r.autoMu.Unlock()
		return !running
	})
	if st := links.autoState[res.Session.ID]; st.Status != app.AutoReviewApproved || len(st.Rounds) != 2 {
		t.Fatalf("2-round state = %+v", st)
	}
	// StopAutoReview on already-finished review returns nil.
	if err := r.StopAutoReview(ctx, source.ID, res.Session.ID); err != nil {
		t.Fatalf("StopAutoReview finished = %v", err)
	}

	// Active StopAutoReview cancels a blocked run.
	blocked := make(chan struct{})
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(mctx context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			select {
			case blocked <- struct{}{}:
			default:
			}
			<-mctx.Done()
			return domain.ModelResult{}, mctx.Err()
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	res2, err := r.Start(ctx, source.ID, NativeReviewInput{Scope: app.ChangeStaged, Model: "router:rev", Auto: true})
	if err != nil {
		t.Fatalf("Start cancelable auto-review = %v", err)
	}
	<-blocked
	if err := r.StopAutoReview(ctx, source.ID, res2.Session.ID); err != nil {
		t.Fatalf("StopAutoReview active = %v", err)
	}
	eventually(t, "stopped auto-review finished", func() bool {
		r.autoMu.Lock()
		_, running := r.autoRuns[res2.Session.ID]
		r.autoMu.Unlock()
		return !running
	})
	// Invalid scope and unavailable model errors.
	if _, err := r.Start(ctx, source.ID, NativeReviewInput{Scope: "bogus", Model: "router:rev"}); err == nil {
		t.Fatal("expected invalid scope error")
	}
	if _, err := r.Start(ctx, source.ID, NativeReviewInput{Scope: app.ChangeStaged, Model: "missing:model"}); !errors.Is(err, app.ErrInvalidNativeReview) {
		t.Fatalf("invalid model = %v", err)
	}
}

func TestWalkthroughsExtraPaths(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	native, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	claude, err := m.CreateSession(ctx, domain.AgentClaude, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})

	block := make(chan struct{})
	modelFn := func(mctx context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		<-block
		if mctx.Err() != nil {
			return domain.ModelResult{}, mctx.Err()
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"steps":[{"title":"t","explanation":"e","hunks":[1]}]}`}}, nil
	}
	w := NewWalkthroughs(ctx, wt, nativeModelFunc(modelFn), walkthroughCatalog{{ID: "router:wt", StructuredOutput: true, ContextWindow: 100000}}, nil)

	// Non-native agent rejected on Status/Start/Cancel.
	if _, err := w.Status(ctx, claude.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{}, false); !errors.Is(err, ErrWalkthroughAgent) {
		t.Fatalf("Status claude = %v", err)
	}
	if _, err := w.Start(ctx, claude.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{}); !errors.Is(err, ErrWalkthroughAgent) {
		t.Fatalf("Start claude = %v", err)
	}
	if _, err := w.Cancel(ctx, claude.ID, WalkthroughTarget{Scope: app.ChangeStaged}); !errors.Is(err, ErrWalkthroughAgent) {
		t.Fatalf("Cancel claude = %v", err)
	}
	// Invalid language & invalid scope.
	if _, err := w.Status(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Language: "xx"}}, false); !errors.Is(err, ErrWalkthroughLang) {
		t.Fatalf("Status bad lang = %v", err)
	}
	if _, err := w.Start(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Language: "xx"}); !errors.Is(err, ErrWalkthroughLang) {
		t.Fatalf("Start bad lang = %v", err)
	}
	if _, err := w.Status(ctx, native.ID, WalkthroughTarget{Scope: "bogus"}, WalkthroughView{}, false); err == nil {
		t.Fatal("expected invalid scope error on Status")
	}
	if _, err := w.Start(ctx, native.ID, WalkthroughTarget{Scope: "bogus"}, WalkthroughChoice{}); err == nil {
		t.Fatal("expected invalid scope error on Start")
	}
	if _, err := w.Cancel(ctx, native.ID, WalkthroughTarget{Scope: "bogus"}); err == nil {
		t.Fatal("expected invalid scope error on Cancel")
	}

	// Idle Status & Cancel.
	if st, err := w.Status(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{}, false); err != nil || st.Status != "idle" {
		t.Fatalf("Status idle = %+v, %v", st, err)
	}
	if st, err := w.Cancel(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}); err != nil || st.Status != "idle" {
		t.Fatalf("Cancel idle = %+v, %v", st, err)
	}

	// Start returns running; second Start returns running; Cancel stops it.
	if st, err := w.Start(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Model: "router:wt"}); err != nil || st.Status != "running" {
		t.Fatalf("Start running = %+v, %v", st, err)
	}
	if st, err := w.Start(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Model: "router:wt"}); err != nil || st.Status != "running" {
		t.Fatalf("Start duplicate running = %+v, %v", st, err)
	}
	if st, err := w.Cancel(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}); err != nil || st.Status != "idle" {
		t.Fatalf("Cancel running = %+v, %v", st, err)
	}
	close(block)

	// Start completes -> verify against empty changes marks stale; Cancel on completed returns completed.
	if _, err := w.Start(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Model: "router:wt"}); err != nil {
		t.Fatalf("Start ok = %v", err)
	}
	eventually(t, "walkthrough done", func() bool {
		st, err := w.Status(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, false)
		return err == nil && st.Status != "running"
	})
	if st, err := w.Cancel(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}); err != nil || st.Status == "idle" {
		t.Fatalf("Cancel completed = %+v, %v", st, err)
	}
	git.changes = nil
	if st, err := w.Status(ctx, native.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, true); err != nil || !st.Stale {
		t.Fatalf("Status stale empty = %+v, %v", st, err)
	}
}

type memWalkthroughCache struct {
	records map[string]WalkthroughRecord
}

func (c *memWalkthroughCache) LoadWalkthrough(_ context.Context, id domain.SessionID, l WalkthroughLookup) (*WalkthroughRecord, error) {
	if rec, ok := c.records[string(id)+"|"+string(l.Scope)+"|"+l.Digest]; ok {
		cp := rec
		return &cp, nil
	}
	for k, rec := range c.records {
		if len(k) > len(string(id)) && k[:len(string(id))] == string(id) && l.Digest == "" {
			cp := rec
			return &cp, nil
		}
	}
	return nil, nil
}
func (c *memWalkthroughCache) SaveWalkthrough(_ context.Context, id domain.SessionID, rec WalkthroughRecord) error {
	if c.records == nil {
		c.records = map[string]WalkthroughRecord{}
	}
	c.records[string(id)+"|"+string(rec.State.Scope)+"|"+rec.Digest] = rec
	return nil
}

func TestReviewCacheHandoffAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	claude, err := m.CreateSession(ctx, domain.AgentClaude, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	links := &autoReviewLinksRepo{}
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:rev", ContextWindow: 100000}}, links)

	// Start rejects non-native source session.
	if _, err := r.Start(ctx, claude.ID, NativeReviewInput{Scope: app.ChangeStaged, Model: "router:rev"}); !errors.Is(err, app.ErrInvalidNativeReview) {
		t.Fatalf("Start claude = %v", err)
	}

	// Start with Handoff: true exercises generateHandoff (after source has at least one turn).
	var calls atomic.Int32
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			switch calls.Add(1) {
			case 1:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Implemented change"}}, nil
			case 2:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Handoff notes"}}, nil
			default:
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Review done"}}, nil
			}
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	if err := m.SendMessage(ctx, source.ID, "implement feature"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "source idle", func() bool {
		s, err := m.GetSession(ctx, source.ID)
		return err == nil && s.Status == domain.StatusIdle
	})
	if res, err := r.Start(ctx, source.ID, NativeReviewInput{
		Scope:   app.ChangeStaged,
		Model:   "router:rev",
		Handoff: true,
		Focus:   "check races",
	}); err != nil || res.Session.ID == "" {
		t.Fatalf("Start with handoff = %+v, %v", res, err)
	}

	// Auto-review DISPUTED branch (fresh source session so factory.start is invoked).
	source2, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	var dCalls atomic.Int32
	factory.start = func(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			if dCalls.Add(1) == 1 {
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Fix it\nReview verdict: CHANGES_REQUESTED"}}, nil
			}
			return domain.ModelResult{Message: domain.ModelMessage{Text: "Not needed\nImplementation verdict: DISPUTED"}}, nil
		})
		return nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
			SessionID:      req.SessionID,
			Conversation:   domain.Conversation{ID: string(req.SessionID), Model: "router:rev"},
			Model:          model,
			Tools:          &nativeTestTools{},
			Repo:           &nativeMemory{},
			PermissionMode: req.PermissionMode,
		}), nil
	}
	resD, err := r.Start(ctx, source2.ID, NativeReviewInput{Scope: app.ChangeStaged, Model: "router:rev", Auto: true})
	if err != nil {
		t.Fatalf("Start disputed = %v", err)
	}
	eventually(t, "disputed auto-review done", func() bool {
		r.autoMu.Lock()
		_, running := r.autoRuns[resD.Session.ID]
		r.autoMu.Unlock()
		return !running
	})
	if st := links.autoState[resD.Session.ID]; st.Status != app.AutoReviewDisputed {
		t.Fatalf("disputed state = %+v", st)
	}

	// Walkthrough cache hit on Start + PR walkthrough with WithPullRequests.
	cache := &memWalkthroughCache{}
	wtModel := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"steps":[{"title":"s1","explanation":"e1","hunks":[1]}]}`}}, nil
	})
	w := NewWalkthroughs(ctx, wt, wtModel, walkthroughCatalog{{ID: "router:wt", StructuredOutput: true, ContextWindow: 100000}}, cache)
	w.WithPullRequests(stubPRResolver{preview: app.PullRequestPreview{
		PullRequestSubject: app.PullRequestSubject{
			PullRequestRef: app.PullRequestRef{Host: "github.com", Repository: "acme/x", Number: 8, URL: "https://github.com/acme/x/pull/8"},
		},
		Snapshot: "snap8",
		Root:     "/repo",
		Files:    []app.PullRequestFile{{Path: "a.go", Diff: "@@ -1 +1 @@\n+hi\n"}},
	}})
	prTarget := WalkthroughTarget{Scope: app.ChangePullRequest, PullRequest: &app.PullRequestSelection{URL: "https://github.com/acme/x/pull/8", Snapshot: "snap8"}}
	if _, err := w.Start(ctx, source.ID, prTarget, WalkthroughChoice{Model: "router:wt"}); err != nil {
		t.Fatalf("PR walkthrough Start = %v", err)
	}
	eventually(t, "PR walkthrough ready", func() bool {
		st, err := w.Status(ctx, source.ID, prTarget, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, true)
		return err == nil && st.Status == "ready"
	})
	// Second Start with cleared in-memory job hits WalkthroughCache directly.
	w.mu.Lock()
	clear(w.jobs)
	w.mu.Unlock()
	if st, err := w.Start(ctx, source.ID, prTarget, WalkthroughChoice{Model: "router:wt", Language: "en"}); err != nil || st.Status != "ready" {
		t.Fatalf("Start cache hit = %+v, %v", st, err)
	}
}

func TestReviewRemainingErrorBranches(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	// Oversized prompt hits checkReviewSize.
	if err := checkReviewSize(app.ModelInfo{ContextWindow: 100}, "too big"); !errors.Is(err, app.ErrInvalidNativeReview) {
		t.Fatalf("checkReviewSize = %v", err)
	}
	// autoReviewSnapshot with empty changes returns empty JSON array, and mismatched root returns error.
	git := &fakeGit{top: "/repo"}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:rev"}}, &autoReviewLinksRepo{})
	snap, err := r.autoReviewSnapshot(ctx, autoReviewRun{
		link: app.NativeReviewLink{SourceID: source.ID, Scope: app.ChangeStaged},
		root: "/repo",
	})
	if err != nil || string(snap.Input) != "[]" {
		t.Fatalf("autoReviewSnapshot empty = %+v, %v", snap, err)
	}
	if _, err := r.autoReviewSnapshot(ctx, autoReviewRun{
		link: app.NativeReviewLink{SourceID: source.ID, Scope: app.ChangeStaged},
		root: "/other",
	}); err == nil {
		t.Fatal("expected root mismatch error")
	}

	// Walkthroughs Status verify cache match when stale + invalid PR target key.
	git.changes = []app.FileChange{{Path: "a.go"}}
	cache := &memWalkthroughCache{}
	wtModel := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"steps":[{"title":"s1","explanation":"e1","hunks":[1]}]}`}}, nil
	})
	w := NewWalkthroughs(ctx, wt, wtModel, walkthroughCatalog{{ID: "router:wt", StructuredOutput: true, ContextWindow: 100000}}, cache)
	if _, err := (WalkthroughTarget{Scope: app.ChangePullRequest}).key(source.ID); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("PR target without selection = %v", err)
	}
	if _, err := w.Start(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Model: "router:wt"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "walkthrough ready", func() bool {
		st, err := w.Status(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, false)
		return err == nil && st.Status == "ready"
	})
	// Change git diff -> pre-populate cache with new digest -> Status(verify=true) returns cached state!
	git.changes = []app.FileChange{{Path: "b.go"}}
	newSnap, err := wt.ChangeSnapshot(ctx, source.ID, app.ChangeStaged)
	if err != nil {
		t.Fatal(err)
	}
	newDigest := walkthroughDigest(newSnap.Input)
	_ = cache.SaveWalkthrough(ctx, source.ID, WalkthroughRecord{
		Digest: newDigest,
		State:  WalkthroughState{Status: "ready", Scope: app.ChangeStaged, WalkthroughChoice: WalkthroughChoice{Model: "router:wt", Language: "en"}, Steps: []WalkthroughStep{{Title: "cached-b"}}},
	})
	st, err := w.Status(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, true)
	if err != nil || len(st.Steps) != 1 || st.Steps[0].Title != "cached-b" {
		t.Fatalf("Status stale cache match = %+v, %v", st, err)
	}
}

func TestReviewAutoDiffChangedDuringReview(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{{ID: "router:rev"}}, &autoReviewLinksRepo{})
	snap, err := wt.ChangeSnapshot(ctx, source.ID, app.ChangeStaged)
	if err != nil {
		t.Fatal(err)
	}
	// Change diff underneath -> checkReviewedDiff reports error.
	git.changes = []app.FileChange{{Path: "b.go"}}
	if err := r.checkReviewedDiff(ctx, autoReviewRun{
		link: app.NativeReviewLink{SourceID: source.ID, Scope: app.ChangeStaged},
		root: "/repo",
	}, nativeReviewSnapshot{Files: snap.Input, Location: snap.Location}); err == nil {
		t.Fatal("expected diff changed error")
	}
}

func TestReviewWalkthroughSelectModelAndSizeErrors(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	wt := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	// Catalog with zero structured-output models fails Start cleanly.
	w := NewWalkthroughs(ctx, wt, nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{}, nil
	}), walkthroughCatalog{{ID: "plain", StructuredOutput: false}}, nil)
	if _, err := w.Start(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{}); err == nil {
		t.Fatal("expected unsupported model error")
	}
	// Status with ErrWalkthroughSize marks Stale and Unverified.
	if err := walkthroughSnapshotError(app.ErrLargeChangeSnapshot); !errors.Is(err, ErrWalkthroughSize) {
		t.Fatalf("walkthroughSnapshotError large = %v", err)
	}
	if err := walkthroughSnapshotError(app.ErrEmptyChangeSnapshot); !errors.Is(err, ErrWalkthroughEmpty) {
		t.Fatalf("walkthroughSnapshotError empty = %v", err)
	}
	if _, err := (WalkthroughTarget{Scope: app.ChangePullRequest, PullRequest: &app.PullRequestSelection{URL: "http://bad", Snapshot: "s"}}).key(source.ID); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("invalid PR url key = %v", err)
	}
	r := NewNativeReviews(ctx, m, wt, walkthroughCatalog{}, &autoReviewLinksRepo{})
	if got, err := r.Links(ctx, "missing-session"); err != nil || len(got) != 0 {
		t.Fatalf("Links missing session = %+v, %v", got, err)
	}
	// Walkthrough model failure transitions state to failed.
	wErr := NewWalkthroughs(ctx, wt, nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{}, errors.New("model boom")
	}), walkthroughCatalog{{ID: "router:wt", StructuredOutput: true, ContextWindow: 100000}}, nil)
	if _, err := wErr.Start(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughChoice{Model: "router:wt"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "walkthrough failed", func() bool {
		st, err := wErr.Status(ctx, source.ID, WalkthroughTarget{Scope: app.ChangeStaged}, WalkthroughView{Choice: WalkthroughChoice{Model: "router:wt", Language: "en"}}, false)
		return err == nil && st.Status == "failed"
	})
}
