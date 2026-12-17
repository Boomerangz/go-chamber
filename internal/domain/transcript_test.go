package domain

import (
	"strings"
	"testing"
)

func TestTranscriptFoldFinalActivityAndRender(t *testing.T) {
	events := []Event{
		{Seq: 1, Type: EventItemUpdated, Item: &Item{ID: "u1", Kind: ItemUserMessage, Text: "hi"}},
		{Seq: 2, Type: EventItemUpdated, Item: &Item{ID: "t1", Kind: ItemCommand, Name: "bash", Input: []byte(`{"command":"ls"}`), Status: ItemCompleted}},
		{Seq: 3, Type: EventItemUpdated, Item: &Item{ID: "a1", Kind: ItemAssistantMessage, Text: "Hello"}},
		{Seq: 4, Type: EventTextDelta, Delta: &Delta{ItemID: "a1", Text: " world"}},
		{Seq: 5, Type: EventTurnEnded, Result: &TurnResult{Text: "fallback"}},
	}
	tr := Fold(events)
	if tr.Final() != "Hello world" {
		t.Fatalf("Final() = %q", tr.Final())
	}
	act := tr.Activity(10)
	if len(act) != 1 || !strings.Contains(act[0], "tool bash ls") {
		t.Fatalf("Activity() = %v", act)
	}
	rendered := tr.Render(30)
	if !strings.Contains(rendered, "earlier transcript cut") || !strings.Contains(rendered, "Hello world") {
		t.Fatalf("Render(30) = %q", rendered)
	}
}


func TestTranscriptLinesAndEmptyCases(t *testing.T) {
	empty := Fold(nil)
	if len(empty.Items()) != 0 || empty.Final() != "" || empty.Render(0) != "" {
		t.Fatalf("unexpected non-empty transcript: %+v", empty)
	}

	events := []Event{
		{Seq: 1, Type: EventItemUpdated, Item: &Item{ID: "r1", Kind: ItemReasoning, Text: "thinking"}},
		{Seq: 2, Type: EventItemUpdated, Item: &Item{ID: "fc1", Kind: ItemFileChange, Path: "a.go", Diff: "+1", Status: ItemCompleted}},
		{Seq: 3, Type: EventItemUpdated, Item: &Item{ID: "p1", Kind: ItemPlan, Text: "1. step"}},
		{Seq: 4, Type: EventItemUpdated, Item: &Item{ID: "d1", Kind: ItemDecision, Text: "allowed"}},
		{Seq: 5, Type: EventItemUpdated, Item: &Item{ID: "s1", Kind: ItemSubagent, Name: "worker", Status: ItemCompleted}},
		{Seq: 6, Type: EventItemUpdated, Item: &Item{ID: "t2", Kind: ItemToolCall, Name: "read_file", Input: []byte(`{"path":"main.go","query":"x"}`), Status: ItemCompleted}},
		{Seq: 7, Type: EventItemUpdated, Item: &Item{ID: "t3", Kind: ItemToolCall, Name: "grep", Input: []byte(`{"pattern":"TODO"}`), Status: ItemCompleted}},
		{Seq: 8, Type: EventItemUpdated, Item: &Item{ID: "u2", Kind: ItemUserMessage, Text: strings.Repeat("x", 300)}},
		{Seq: 9, Type: EventTurnEnded, Result: &TurnResult{Text: "final from turn"}},
	}
	tr := Fold(events)
	if got := tr.Final(); got != "final from turn" {
		t.Fatalf("Final() fallback = %q, want 'final from turn'", got)
	}
	if len(tr.Items()) != 8 {
		t.Fatalf("Items() len = %d, want 8", len(tr.Items()))
	}
	rendered := tr.Render(0)
	for _, want := range []string{"edit a.go", "plan: 1. step", "request: allowed", "subagent: worker", "tool read_file main.go", "tool grep TODO", "user:"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("Render(0) missing %q in:\n%s", want, rendered)
		}
	}
}
