package tui

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
	"github.com/igorzygin/dsx/internal/domain"
)

type failingSendBackend struct{ *fakeBackend }

func (f failingSendBackend) SendMessage(context.Context, domain.SessionID, string) error {
	return &url.Error{Op: "Post", URL: "http://localhost/api/sessions/long-id/messages", Err: errors.New("connection refused")}
}

func auditChat(t *testing.T) *Model {
	t.Helper()
	m, err := NewModel(Options{Store: &memStore{}})
	if err != nil {
		t.Fatal(err)
	}
	m.backend = newFakeBackend()
	m.profile.Name = "test"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(sessionAttachedMsg{session: domain.SessionSnapshot{ID: "a", Cwd: "/first", Agent: domain.AgentClaude}})
	return m
}

func TestAuditDraftsRestoreTextAndCursorAndKeepFailedSend(t *testing.T) {
	m := auditChat(t)
	m.composer.SetValue("draft a\nnext")
	m.composer.CursorStart()
	m.composer.CursorUp()
	m.composer.SetCursor(3)
	m.Update(sessionAttachedMsg{session: domain.SessionSnapshot{ID: "b", Cwd: "/second"}})
	if m.composer.Value() != "" {
		t.Fatal("draft carried into another session")
	}
	m.Update(sessionAttachedMsg{session: domain.SessionSnapshot{ID: "a", Cwd: "/first"}})
	if m.composer.Value() != "draft a\nnext" || m.composer.Line() != 0 || m.composer.LineInfo().ColumnOffset != 3 {
		t.Fatal("draft or cursor not restored")
	}
	m.backend = failingSendBackend{newFakeBackend()}
	_, cmd := m.Update(keyMsg("enter"))
	m.Update(cmd())
	v := m.View()
	if m.composer.Value() != "draft a\nnext" || !strings.Contains(v, "connection refused") || strings.Contains(v, "http://localhost") {
		t.Fatalf("failed send must retain draft and display the cause: %s", v)
	}
	m.Update(keyMsg("ctrl+u"))
	if m.composer.Value() != "ft a\nnext" {
		t.Fatalf("Ctrl+U did not edit the draft: %q", m.composer.Value())
	}
}

func TestAuditSlashCommandsAndPermissionFitNarrowTerminal(t *testing.T) {
	m := auditChat(t)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m.Update(keyMsg("/"))
	for range 12 {
		m.Update(keyMsg("down"))
	}
	if !strings.Contains(m.View(), "/diff") || strings.Count(m.View(), "\n") >= 18 || lipgloss.Width(m.View()) > 60 {
		t.Fatalf("slash menu did not scroll within terminal bounds (%d x %d):\n%s", lipgloss.Width(m.View()), lipgloss.Height(m.View()), m.View())
	}
	m.composer.SetValue("/model")
	m.updateAutocomplete()
	m.Update(keyMsg("enter"))
	if m.modal != modalModel {
		t.Fatal("exact slash command did not run")
	}
	m.Update(keyMsg("esc"))
	req := domain.Request{ID: "r", SessionID: "a", Kind: domain.RequestPermission, State: domain.RequestPending, Payload: json.RawMessage(`{"input":{"command":"echo sample"}}`)}
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{Type: domain.EventRequestOpened, Request: &req}}})
	m.Update(keyMsg("v"))
	v := m.View()
	if !strings.Contains(v, "/first") || strings.Contains(v, "Enter steer") || strings.Contains(v, "Message agent") || strings.Count(v, "\n") >= 18 {
		t.Fatalf("permission details covered the header or showed composer hints: %s", v)
	}
	m.Update(keyMsg("esc"))
	_, cmd := m.Update(keyMsg("esc"))
	if cmd == nil {
		t.Fatal("Esc did not decline the request")
	}
	m.Update(cmd())
	fb := m.backend.(*fakeBackend)
	if len(fb.answers) != 1 || fb.answers[0].Allow {
		t.Fatal("Esc must decline without granting access")
	}
}

func TestAuditRenderDeniedToolAndClaudeEdit(t *testing.T) {
	tr := remoteclient.NewTranscript(domain.SessionSnapshot{ID: "a", Agent: domain.AgentClaude})
	tr.Items = []domain.Item{
		{ID: "denied", Name: "Bash", Kind: domain.ItemCommand, Status: domain.ItemCompleted, Decision: domain.DecisionDenied},
		{ID: "edit", Kind: domain.ItemFileChange, Status: domain.ItemCompleted, Name: "Edit", Path: "a.go", Input: json.RawMessage(`{"old_string":"x := 1\ny := 2","new_string":"x := 1\ny := 3\nz := 4"}`)},
	}
	tr.SetAllExpanded(true)
	view := RenderTranscript(tr, 80, defaultStyles())
	if strings.Contains(view, "✓ Bash") || !strings.Contains(view, "Not run") || !strings.Contains(view, "-y := 2") {
		t.Fatalf("incorrect transcript: %s", view)
	}
	files := DiffFiles(tr)
	if len(files) != 1 || files[0].Adds != 2 || files[0].Dels != 1 || !strings.Contains(files[0].Diff, "+z := 4") {
		t.Fatalf("incorrect Edit diff: %+v", files)
	}
}

func TestAuditModelFilterAndAutoGrowingComposer(t *testing.T) {
	m := auditChat(t)
	m.composer.SetValue(strings.Repeat("Проверь последние изменения в текущей ветке. ", 6))
	m.syncChatLayout()
	if m.composer.Height() < 4 {
		t.Fatalf("wrapped draft only gets %d lines", m.composer.Height())
	}
	m.transcript.Session.Model = "sonnet"
	m.execSlashCommand(remoteclient.SlashCommand{Kind: remoteclient.CmdModel})
	m.Update(modelsLoadedMsg{agent: domain.AgentClaude, id: m.modelLoadID, models: []app.ModelInfo{{ID: "opus"}, {ID: "sonnet"}}})
	if !strings.Contains(m.View(), "sonnet (current)") || !strings.Contains(m.View(), "This session") {
		t.Fatal("missing current model or scope")
	}
	m.Update(keyMsg("o"))
	m.Update(keyMsg("p"))
	if strings.Contains(m.View(), "sonnet (current)") || !strings.Contains(m.View(), "opus") {
		t.Fatal("model filter did not narrow the list")
	}
}

func TestChatTerminalControlKeys(t *testing.T) {
	m := auditChat(t)
	backend := m.backend.(*fakeBackend)
	ctrlC := tea.KeyMsg{Type: tea.KeyCtrlC}
	ctrlD := tea.KeyMsg{Type: tea.KeyCtrlD}

	m.composer.SetValue("/mod")
	m.updateAutocomplete()
	m.Update(ctrlC)
	if m.composer.Value() != "" || m.compActive || backend.closed {
		t.Fatal("Ctrl+C should clear the draft and close completion")
	}

	m.composer.SetValue("abc")
	m.composer.SetCursor(1)
	m.Update(ctrlD)
	if m.composer.Value() != "ac" || backend.closed {
		t.Fatal("Ctrl+D with text should delete the character to the right")
	}

	m.transcript.Session.Status = domain.StatusRunning
	_, cmd := m.Update(ctrlC)
	if cmd == nil {
		t.Fatal("Ctrl+C should interrupt the running turn")
	}
	m.Update(cmd())
	if backend.interrupted != 1 || backend.closed || m.composer.Value() != "ac" {
		t.Fatal("interrupt should keep the chat and its draft")
	}

	m.composer.Reset()
	m.Update(ctrlD)
	if backend.closed {
		t.Fatal("Ctrl+D should keep a running chat open")
	}
	m.transcript.Session.Status = domain.StatusIdle
	m.modal = modalHelp
	m.Update(ctrlC)
	if m.modal != modalNone || backend.closed {
		t.Fatal("Ctrl+C should close an open dialog")
	}
	_, cmd = m.Update(ctrlD)
	if cmd == nil {
		t.Fatal("Ctrl+D in an empty idle chat should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok || !backend.closed {
		t.Fatal("Ctrl+D should close the backend and quit")
	}

	m = auditChat(t)
	backend = m.backend.(*fakeBackend)
	_, cmd = m.Update(ctrlC)
	if cmd == nil {
		t.Fatal("Ctrl+C in an empty idle chat should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok || !backend.closed {
		t.Fatal("Ctrl+C should close the backend and quit")
	}

	m = auditChat(t)
	m.screen, m.transcript = screenFolders, nil
	_, cmd = m.Update(ctrlC)
	if cmd == nil {
		t.Fatal("Ctrl+C should also quit before a chat is open")
	}
}
