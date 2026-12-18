package nativecore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeLocalTextSnapshotSharesTheWorkspaceBudgetWithoutOpeningItsName(t *testing.T) {
	calls := 0
	r := NativeRuntime{cfg: NativeRuntimeConfig{LoadWorkspaceFile: func(_ context.Context, path string, limit int) (string, error) {
		calls++
		if path != "actual.txt" || limit != 32<<10 {
			t.Fatalf("unexpected workspace read %q at %d bytes", path, limit)
		}
		return "workspace content", nil
	}}}
	marker := func(name, text string) string {
		return "@text(" + strings.Repeat("a", 32) + "," + base64.StdEncoding.EncodeToString([]byte(name)) + "." + base64.StdEncoding.EncodeToString([]byte(text)) + ")"
	}
	name := `Report @"private.txt"`
	input := "Compare " + marker(name, "Снимок") + ` with @"actual.txt" twice ` + marker(name, "Снимок")
	got := r.messageWithAttachments(t.Context(), input, nil)
	head, jsonText, found := strings.Cut(got, workspaceFileContext)
	var attachments []workspaceAttachment
	if !found || json.Unmarshal([]byte(jsonText), &attachments) != nil || len(attachments) != 2 || calls != 1 {
		t.Fatalf("attachment result %q, reads %d", got, calls)
	}
	if head != `Compare [File: Report @"private.txt"] with @"actual.txt" twice [File: Report @"private.txt"]` ||
		attachments[0].Path != name || attachments[0].Text == nil || *attachments[0].Text != "Снимок" {
		t.Fatalf("unexpected model input %q", got)
	}

	got = r.messageWithAttachments(t.Context(), marker("large.txt", strings.Repeat("z", (32<<10)+1)), nil)
	if !strings.Contains(got, "size limit") || strings.Contains(got, strings.Repeat("z", 100)) {
		t.Fatalf("oversized file was not rejected")
	}
}

func TestNativeGoalKeepsTheLocalSnapshotInTheFirstTurn(t *testing.T) {
	marker := "@text(" + strings.Repeat("a", 32) + "," + base64.StdEncoding.EncodeToString([]byte("plan.txt")) + "." + base64.StdEncoding.EncodeToString([]byte("Plan bytes")) + ")"
	repo := &nativeMemory{}
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if prompt := req.Messages[0].Text; !strings.Contains(prompt, "Follow [File: plan.txt]") || !strings.Contains(prompt, `"text":"Plan bytes"`) || strings.Contains(prompt, marker) {
			t.Errorf("model did not receive the goal and snapshot: %q", prompt)
		}
		return domain.ModelResult{}, errors.New("end after first request")
	})
	r := nativeTestRuntime(t, model, &nativeTestTools{}, repo)
	if err := r.SendGoal(t.Context(), "t", app.GoalCommand{Kind: "set", Objective: "Follow " + marker}, nil); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	saved, _ := repo.LoadConversation(t.Context(), "native")
	if saved.Goal == nil || saved.Goal.Objective != "Follow [File: plan.txt]" {
		t.Fatalf("goal objective = %+v", saved.Goal)
	}
}
