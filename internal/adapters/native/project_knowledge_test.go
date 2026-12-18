package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectKnowledgeToolLinksOnlyAnExistingSessionInTheProject(t *testing.T) {
	tools, _ := projectKnowledgeFixture(t)
	definitions := tools.Definitions()
	if len(definitions) != 1 || definitions[0].Name != projectKnowledgeTool || !json.Valid(definitions[0].Parameters) {
		t.Fatalf("invalid tool definition: %+v", definitions)
	}
	read := func(arguments string) domain.ProjectEntry {
		t.Helper()
		var entry domain.ProjectEntry
		runProjectKnowledge(t, tools, arguments, &entry)
		return entry
	}
	plan := read(`{"action":"create","kind":"plan","title":"Keep reports current","body":"Original"}`)
	if !plan.FromAgent || plan.SessionID != "" || plan.Revision != 1 {
		t.Fatalf("unexpected saved plan: %+v", plan)
	}
	args := func(extra string) string {
		return fmt.Sprintf(`{"action":"link_session","id":%q,"revision":%d%s}`, plan.ID, plan.Revision, extra)
	}
	if _, err := tools.Execute(t.Context(), knowledgeCall(args(`,"sessionId":"outside"`))); !errors.Is(err, knowledge.ErrProjectPlanSession) {
		t.Fatalf("foreign session should be refused, got %v", err)
	}
	if _, err := tools.Execute(t.Context(), knowledgeCall(args(`,"title":"smuggled edit"`))); err == nil {
		t.Fatal("accepted an edit in the link request")
	}
	linked := read(args(""))
	if linked.SessionID != tools.session || linked.Revision != 2 || linked.Title != plan.Title {
		t.Fatalf("unexpected linked plan: %+v", linked)
	}
	if _, err := tools.Execute(t.Context(), knowledgeCall(args(`,"sessionId":""`))); !errors.Is(err, knowledge.ErrProjectEntryChanged) {
		t.Fatalf("stale unlink should fail, got %v", err)
	}
	edited := read(fmt.Sprintf(`{"action":"update","id":%q,"revision":%d,"body":"Edited"}`, linked.ID, linked.Revision))
	if edited.SessionID != tools.session || edited.Body != "Edited" || edited.Revision != 3 {
		t.Fatalf("edit should preserve the link: %+v", edited)
	}
	plan = edited
	cleared := read(args(`,"sessionId":""`))
	if cleared.SessionID != "" || cleared.Body != "Edited" {
		t.Fatalf("unlink should preserve the note body: %+v", cleared)
	}
	for _, invalid := range []string{
		`{"action":"list","sessionId":"inside"}`,
		`{"action":"list","unexpected":true}`,
		`{"action":"list"} {}`,
		`{"action":"remove"}`,
	} {
		if _, err := tools.Execute(t.Context(), knowledgeCall(invalid)); err == nil {
			t.Errorf("accepted invalid input %s", invalid)
		}
	}
}

func TestProjectKnowledgeToolFiltersReadyTodosAndLimitsSummaries(t *testing.T) {
	tools, scope := projectKnowledgeFixture(t)
	save := func(entry domain.ProjectEntry) domain.ProjectEntry {
		t.Helper()
		saved, err := tools.knowledge.Save(t.Context(), scope, entry, false)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	plan := save(domain.ProjectEntry{Kind: domain.ProjectPlan, Title: "Release"})
	prerequisite := save(domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Closed", Done: true, PlanID: plan.ID})
	ready := save(domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Ready", Body: "Review Changelog", PlanID: plan.ID, DependsOn: []string{prerequisite.ID}})
	save(domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Blocked", Body: "Review Changelog", PlanID: plan.ID, DependsOn: []string{ready.ID}})
	save(domain.ProjectEntry{Kind: domain.ProjectNote, Title: "Changelog note", PlanID: plan.ID})
	save(domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Unrelated", Body: "Review Changelog"})
	for i := range 35 {
		save(domain.ProjectEntry{Kind: domain.ProjectNote, Title: fmt.Sprintf("Decision %d", i)})
	}
	var summaries []knowledgeSummary
	runProjectKnowledge(t, tools, fmt.Sprintf(`{"action":"list","kind":"todo","ready":true,"query":"  CHANGELOG  ","planId":%q}`, plan.ID), &summaries)
	if len(summaries) != 1 || summaries[0].ID != ready.ID || len(summaries[0].DependsOn) != 1 || summaries[0].DependsOn[0] != prerequisite.ID {
		t.Fatalf("unexpected ready todos: %+v", summaries)
	}
	runProjectKnowledge(t, tools, `{"action":"list","kind":"note"}`, &summaries)
	if len(summaries) != 30 {
		t.Fatalf("expected 30 summaries, got %d", len(summaries))
	}
	var item domain.ProjectEntry
	runProjectKnowledge(t, tools, fmt.Sprintf(`{"action":"get","id":%q}`, ready.ID), &item)
	if item.Body != ready.Body || item.Revision != ready.Revision {
		t.Fatalf("unexpected item: %+v", item)
	}
}

func projectKnowledgeFixture(t *testing.T) (knowledgeTools, knowledge.ProjectKnowledgeScope) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := t.TempDir()
	for id, dir := range map[domain.SessionID]string{"inside": root, "outside": t.TempDir()} {
		session, err := domain.NewSession(id, domain.AgentNative, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(t.Context(), session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	knowledge := knowledge.NewProjectKnowledge(store.ProjectKnowledge(), func(context.Context, string) (string, error) {
		return "", app.ErrNotRepository
	}, fsys.Reader{}, time.Now).WithSessions(store.Sessions())
	scope, err := knowledge.Resolve(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	return knowledgeTools{NativeTools: noTools{}, knowledge: knowledge, folder: root, session: "inside"}, scope
}

func knowledgeCall(arguments string) domain.ModelToolCall {
	return domain.ModelToolCall{Name: projectKnowledgeTool, Arguments: json.RawMessage(arguments)}
}

func runProjectKnowledge(t *testing.T, tools knowledgeTools, arguments string, output any) {
	t.Helper()
	call := knowledgeCall(arguments)
	read := strings.Contains(arguments, `"action":"list"`) || strings.Contains(arguments, `"action":"get"`)
	if tools.NeedsApproval(call) == read {
		t.Fatalf("unexpected approval requirement for %s", arguments)
	}
	raw, err := tools.Execute(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), output); err != nil {
		t.Fatal(err)
	}
}
