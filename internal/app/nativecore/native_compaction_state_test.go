package nativecore

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func call(id, name, args string) domain.ModelMessage {
	return domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: id, Name: name, Arguments: []byte(args)}}}
}

func result(id, text string) domain.ModelMessage {
	return domain.ModelMessage{Role: "tool", CallID: id, Text: text}
}

// compactWith runs /compact over history, the summarizer answering notes, and
// returns what it was asked and what was saved.
func compactWith(t *testing.T, history []domain.ModelMessage, notes string) (domain.ModelRequest, []domain.ModelMessage, domain.TurnResult) {
	t.Helper()
	var asked domain.ModelRequest
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		asked = req
		return domain.ModelResult{Message: domain.ModelMessage{Text: notes}}, nil
	})
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "n", Messages: history}, Model: model, Tools: &nativeTestTools{}, Repo: repo})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "/compact"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	saved, _ := repo.LoadConversation(context.Background(), "n")
	return asked, saved.Messages, *events[len(events)-1].Result
}

const plan = `{"plan":[{"step":"Read the parser","status":"completed"},{"step":"Fix the bug","status":"in_progress"}]}`

func TestNativeSummaryCarriesTheFilesAndThePlanVerbatim(t *testing.T) {
	history := []domain.ModelMessage{
		{Role: "user", Text: strings.Repeat("Fix the parser. ", 200)},
		call("1", "read", `{"path":"parser.go"}`), result("1", "package parser"),
		call("2", "read", `{"path":"lexer.go"}`), result("2", "package parser"),
		call("3", "edit", `{"path":"lexer.go","old_text":"a","new_text":"b"}`), result("3", "Edited lexer.go"),
		call("4", "update_plan", plan), result("4", "Plan updated"),
		call("5", "read", `not json`), result("5", "Tool error"),
		{Role: "assistant", Text: "Fixed the lexer."},
		{Role: "user", Text: "now run the tests"},
	}
	asked, saved, res := compactWith(t, history, "## Objective\nFix the parser.")
	if res.IsError {
		t.Fatal(res.Error)
	}
	for _, section := range []string{"## Objective", "## Constraints", "## Decisions", "## Progress", "## Verification", "## Open work"} {
		if !strings.Contains(asked.Instructions, section) {
			t.Fatalf("the summary prompt does not ask for %s", section)
		}
	}
	state := saved[0].Compaction
	if state == nil || state.Notes != "## Objective\nFix the parser." || !slices.Equal(state.Read, []string{"parser.go"}) || !slices.Equal(state.Modified, []string{"lexer.go"}) {
		t.Fatalf("%+v", state)
	}
	text := saved[0].Text
	for _, want := range []string{"Fix the parser.", "Modified: lexer.go", "Read: parser.go", "- [x] Read the parser", "- [ ] **Fix the bug**"} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary lacks %q:\n%s", want, text)
		}
	}
}

func TestNativeSummaryTracksAppliedPatchPaths(t *testing.T) {
	history := []domain.ModelMessage{
		call("read", "read", `{"path":"a.go"}`), result("read", "package a"),
		call("ok", "apply_patch", `{"input":"*** Begin Patch\n*** Update File: a.go\n*** Move to: b.go\n*** Add File: c.go\n+package c\n*** Delete File: d.go\n*** End Patch"}`), result("ok", "R a.go -> b.go (+0 -0)\nA c.go\nD d.go"),
		call("dry", "apply_patch", `{"input":"*** Begin Patch\n*** Delete File: dry.go\n*** End Patch","dry_run":true}`), result("dry", "preview"),
		call("fail", "apply_patch", `{"input":"*** Begin Patch\n*** Delete File: failed.go\n*** End Patch"}`), result("fail", "Tool error: denied"),
	}
	state := carryForward(nil, history)
	if len(state.Read) != 0 || !slices.Equal(state.Modified, []string{"a.go", "b.go", "c.go", "d.go"}) {
		t.Fatalf("unexpected files: %+v", state)
	}
}

func TestNativeSummaryUpdatesTheEarlierOne(t *testing.T) {
	earlier := &domain.CompactionState{Notes: "## Objective\nShip the parser.", Read: []string{"go.mod", "lexer.go"}, Modified: []string{"parser.go"}, Plan: "- [ ] **Ship**\n"}
	history := []domain.ModelMessage{
		{Role: "user", Summary: true, Compaction: earlier, Text: summaryText(earlier)},
		{Role: "user", Text: strings.Repeat("Also handle comments. ", 200)},
		call("1", "write", `{"path":"lexer.go","content":"x"}`), result("1", "Wrote lexer.go"),
		call("2", "read", `{"path":"parser.go"}`), result("2", "package parser"),
		{Role: "assistant", Text: "Done."},
		{Role: "user", Text: "thanks"},
	}
	asked, saved, res := compactWith(t, history, "## Objective\nShip the parser with comments.")
	if res.IsError {
		t.Fatal(res.Error)
	}
	if !strings.Contains(asked.Instructions, "update it") || asked.Messages[0].Text != "Earlier summary:\n## Objective\nShip the parser." {
		t.Fatalf("the earlier summary was not given to be updated: %q / %q", asked.Instructions, asked.Messages[0].Text)
	}
	state := saved[0].Compaction
	if !slices.Equal(state.Modified, []string{"parser.go", "lexer.go"}) || !slices.Equal(state.Read, []string{"go.mod"}) || state.Plan != earlier.Plan {
		t.Fatalf("files or plan lost in the update: %+v", state)
	}
}

func TestNativeSummaryOfOnlyAnEarlierSummaryIsNothingToCompact(t *testing.T) {
	earlier := &domain.CompactionState{Notes: "notes"}
	history := []domain.ModelMessage{{Role: "user", Summary: true, Compaction: earlier, Text: summaryText(earlier)}, {Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}}
	_, saved, res := compactWith(t, history, "again")
	if res.Text != "Nothing to compact yet." || saved != nil && saved[0].Compaction.Notes != "notes" {
		t.Fatalf("%+v", res)
	}
}

func TestNativeSummaryFileListsKeepTheLatest(t *testing.T) {
	history := []domain.ModelMessage{{Role: "user", Text: "task"}}
	for i := range maxSummaryFiles + 5 {
		id := string(rune('a'+i%26)) + string(rune('a'+i/26))
		history = append(history, call(id, "read", `{"path":"f`+id+`.go"}`), result(id, "x"))
	}
	state := carryForward(nil, history)
	if len(state.Read) != maxSummaryFiles || state.Read[len(state.Read)-1] != "f"+string(rune('a'+(maxSummaryFiles+4)%26))+string(rune('a'+(maxSummaryFiles+4)/26))+".go" {
		t.Fatalf("%d files, last %q", len(state.Read), state.Read[len(state.Read)-1])
	}
}

func TestNativeSummaryLeavesOutAPlanTheContextStillRevises(t *testing.T) {
	history := []domain.ModelMessage{
		{Role: "user", Text: strings.Repeat("Fix the parser. ", 200)},
		call("1", "update_plan", plan), result("1", "Plan updated"),
		{Role: "assistant", Text: "Planned."},
		{Role: "user", Text: "go on"},
		call("2", "update_plan", `{"plan":[{"step":"Fix the bug","status":"completed"}]}`), result("2", "Plan updated"),
	}
	_, saved, res := compactWith(t, history, "## Objective\nFix the parser.")
	if res.IsError || strings.Contains(saved[0].Text, "## Plan") || !strings.Contains(saved[0].Compaction.Plan, "Read the parser") {
		t.Fatalf("%v\n%s", res.Error, saved[0].Text)
	}
}
