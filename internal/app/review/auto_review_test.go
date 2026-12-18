package review

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestAutoReviewStopsAfterFiveReviews(t *testing.T) {
	state := app.NativeAutoReview{Status: app.AutoReviewReviewing}
	for round := 1; round <= 5; round++ {
		if err := acceptAutoReview(&state, "Finding\n\nReview verdict: CHANGES_REQUESTED"); err != nil {
			t.Fatal(err)
		}
		if len(state.Rounds) != round {
			t.Fatalf("round %d: %+v", round, state)
		}
		if round < 5 {
			if state.Status != app.AutoReviewImplementing {
				t.Fatalf("round %d: %+v", round, state)
			}
			if err := acceptAutoImplementation(&state, "Fixed it\n\nImplementation verdict: UPDATED"); err != nil {
				t.Fatal(err)
			}
			if state.Status != app.AutoReviewReviewing {
				t.Fatalf("round %d: %+v", round, state)
			}
		}
	}
	if state.Status != app.AutoReviewLimitReached || state.Rounds[4].Findings != "Finding" || state.Rounds[4].Response != "" {
		t.Fatalf("terminal state %+v", state)
	}
}

func TestAutoReviewKeepsBothPositionsOnDispute(t *testing.T) {
	state := app.NativeAutoReview{Status: app.AutoReviewReviewing}
	if err := acceptAutoReview(&state, "The change drops a necessary check.\n\nReview verdict: CHANGES_REQUESTED"); err != nil {
		t.Fatal(err)
	}
	if err := acceptAutoImplementation(&state, "The check moved to the caller.\nImplementation verdict: DISPUTED"); err != nil {
		t.Fatal(err)
	}
	if state.Status != app.AutoReviewDisputed || len(state.Rounds) != 1 || state.Rounds[0].Findings != "The change drops a necessary check." || state.Rounds[0].Response != "The check moved to the caller." {
		t.Fatalf("terminal state %+v", state)
	}
}

func TestAutoReviewDoesNotForwardAnInvalidVerdict(t *testing.T) {
	state := app.NativeAutoReview{Status: app.AutoReviewReviewing}
	if err := acceptAutoReview(&state, "Looks fine, but the patch ended in a syntax error"); err == nil || !strings.Contains(err.Error(), "verdict") {
		t.Fatalf("unexpected verdict error %v", err)
	}
	if state.Status != app.AutoReviewReviewing || len(state.Rounds) != 0 {
		t.Fatalf("malformed verdict changed state %+v", state)
	}
	if err := acceptAutoReview(&state, "No actionable findings.\nReview verdict: APPROVED"); err != nil || state.Status != app.AutoReviewApproved {
		t.Fatalf("valid approval %+v, %v", state, err)
	}
}

func TestAutoReviewReviewerCannotWriteEvenWithFullAccessRuntime(t *testing.T) {
	ctx := context.Background()
	tools := &nativeTestTools{permission: true}
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if len(req.Messages) == 1 {
			return domain.ModelResult{Message: domain.ModelMessage{ToolCalls: []domain.ModelToolCall{{ID: "attempt", Name: "write", Arguments: json.RawMessage(`{}`)}}}}, nil
		}
		if got := req.Messages[len(req.Messages)-1].Text; !strings.Contains(got, "read-only") {
			t.Errorf("write attempt returned %q", got)
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "The reviewer stayed read-only."}}, nil
	})
	r := nativecore.NewNativeRuntime(nativecore.NativeRuntimeConfig{
		SessionID: "reviewer", Conversation: domain.Conversation{ID: "conversation", Model: "router:review"},
		Model: model, Tools: tools, Repo: &nativeMemory{}, PermissionMode: "full-access",
	})
	defer func() { _ = r.Close() }()
	if err := r.SendAutoReview(ctx, "review", "Review the patch", true, make(chan domain.TurnResult, 1)); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if result := events[len(events)-1].Result; tools.calls != 0 || result.IsError || !result.AutoReview {
		t.Fatalf("write calls %d, result %+v", tools.calls, result)
	}
}

func TestAutoReviewChecksThatFindingsStillMatchTheSelectedDiff(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo", changes: []app.FileChange{{Path: "a.go"}}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	r := NewNativeReviews(ctx, m, worktrees, nil, nil)
	initial, err := worktrees.ChangeSnapshot(ctx, source.ID, app.ChangeStaged)
	if err != nil {
		t.Fatal(err)
	}
	run := autoReviewRun{link: app.NativeReviewLink{SourceID: source.ID, Scope: app.ChangeStaged}, root: initial.Root}
	reviewed := nativeReviewSnapshot{Files: initial.Input, Location: initial.Location}
	if err := r.checkReviewedDiff(ctx, run, reviewed); err != nil {
		t.Fatalf("unchanged staged diff: %v", err)
	}
	git.changes = []app.FileChange{{Path: "b.go"}}
	if err := r.checkReviewedDiff(ctx, run, reviewed); err == nil || !strings.Contains(err.Error(), "changed during review") {
		t.Fatalf("a changed staged diff was accepted: %v", err)
	}
}
