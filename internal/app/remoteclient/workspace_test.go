package remoteclient

import (
	"testing"
	"time"

	"github.com/igorzygin/dsx/internal/domain"
)

func TestTranscriptFoldingPaginationAndExpansion(t *testing.T) {
	tr := NewTranscript(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentClaude, Cwd: "/p"})

	// Initial page: newest items seq 10..12.
	tr.ApplyInitialPage(HistoryPage{
		HasMore: true,
		Events: []domain.Event{
			{Seq: 10, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i2", SessionID: "s1", Kind: domain.ItemUserMessage, Text: "later"}},
			{Seq: 11, SessionID: "s1", Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "i3", Text: "hel"}},
			{Seq: 12, SessionID: "s1", Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "i3", Text: "lo"}},
		},
	})
	if tr.OldestSeq != 10 || tr.LastSeq != 12 || !tr.HasMoreHistory {
		t.Fatalf("initial bounds: oldest=%d last=%d more=%v", tr.OldestSeq, tr.LastSeq, tr.HasMoreHistory)
	}
	if len(tr.Items) != 2 || tr.Items[1].Text != "hello" {
		t.Fatalf("items after initial = %+v", tr.Items)
	}

	// Prepend older history page with overlap on i2.
	added := tr.PrependPage(HistoryPage{
		HasMore: false,
		Events: []domain.Event{
			{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i1", SessionID: "s1", Kind: domain.ItemUserMessage, Text: "first"}},
			{Seq: 10, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i2", SessionID: "s1", Kind: domain.ItemUserMessage, Text: "later"}},
		},
	})
	if added != 1 || tr.OldestSeq != 1 || tr.HasMoreHistory || len(tr.Items) != 3 || tr.Items[0].ID != "i1" {
		t.Fatalf("after prepend: added=%d oldest=%d items=%+v", added, tr.OldestSeq, tr.Items)
	}

	// Other-session events are ignored; quota events apply globally.
	tr.Apply(domain.Event{Seq: 99, SessionID: "other", Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "x", Text: "nope"}})
	if len(tr.Items) != 3 {
		t.Fatalf("other session leaked into items")
	}
	tr.Apply(domain.Event{Type: domain.EventQuota, Quota: &domain.QuotaSnapshot{Agent: domain.AgentClaude}})
	if _, ok := tr.Quotas[domain.AgentClaude]; !ok {
		t.Fatalf("quota not stored")
	}

	// Turn lifecycle, usage, todos, goal, and requests.
	tr.Apply(domain.Event{Seq: 13, SessionID: "s1", Type: domain.EventTurnStarted})
	if tr.Session.Status != domain.StatusRunning {
		t.Fatalf("status = %q, want running", tr.Session.Status)
	}
	t0 := time.Unix(100, 0)
	tr.Apply(domain.Event{Seq: 14, SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "r2", SessionID: "s1", Kind: domain.RequestPermission, State: domain.RequestPending, OpenedAt: t0.Add(time.Second)}})
	tr.Apply(domain.Event{Seq: 15, SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "r1", SessionID: "s1", Kind: domain.RequestQuestion, State: domain.RequestPending, OpenedAt: t0}})
	reqs := tr.PendingRequests()
	if len(reqs) != 2 || reqs[0].ID != "r1" || reqs[1].ID != "r2" {
		t.Fatalf("PendingRequests order = %+v", reqs)
	}
	tr.Apply(domain.Event{Seq: 16, SessionID: "s1", Type: domain.EventRequestResolved, Request: &domain.Request{ID: "r1", SessionID: "s1", State: domain.RequestResolved}})
	if len(tr.PendingRequests()) != 1 {
		t.Fatalf("expected 1 pending request after resolve")
	}

	tr.Apply(domain.Event{Seq: 17, SessionID: "s1", Type: domain.EventUsage, Usage: &domain.Usage{InputTokens: 500}})
	tr.Apply(domain.Event{Seq: 18, SessionID: "s1", Type: domain.EventTodo, Todos: []domain.TodoItem{{Content: "ship"}}})
	tr.Apply(domain.Event{Seq: 19, SessionID: "s1", Type: domain.EventGoal, Goal: &domain.Goal{Objective: "done"}})
	tr.Apply(domain.Event{Seq: 20, SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{InterruptionReason: domain.ExitCrashed}})
	if tr.Session.Status != domain.StatusInterrupted || tr.LastUsage.InputTokens != 500 || len(tr.Todos) != 1 || tr.Goal.Objective != "done" {
		t.Fatalf("unexpected transcript state: status=%s usage=%+v todos=%+v goal=%+v", tr.Session.Status, tr.LastUsage, tr.Todos, tr.Goal)
	}
	tr.Apply(domain.Event{Seq: 21, SessionID: "s1", Type: domain.EventGoal})
	tr.Apply(domain.Event{Seq: 22, SessionID: "s1", Type: domain.EventTurnEnded})
	if tr.Goal != nil || tr.Session.Status != domain.StatusIdle {
		t.Fatalf("expected cleared goal and idle status")
	}

	// Empty PrependPage and nil event payloads are no-ops.
	if added := tr.PrependPage(HistoryPage{}); added != 0 {
		t.Fatalf("empty prepend added = %d", added)
	}
	tr.Apply(domain.Event{Seq: 23, SessionID: "s1", Type: domain.EventSessionState, Session: &domain.SessionSnapshot{ID: "s1", Title: "Renamed"}})
	if tr.Session.Title != "Renamed" {
		t.Fatalf("session state title = %q", tr.Session.Title)
	}
	tr.Apply(domain.Event{Seq: 24, SessionID: "s1", Type: domain.EventItemUpdated})
	tr.Apply(domain.Event{Seq: 25, SessionID: "s1", Type: domain.EventTextDelta})
	// Tie-break PendingRequests by ID when OpenedAt is equal.
	tr.Apply(domain.Event{Seq: 26, SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "rb", SessionID: "s1", State: domain.RequestPending, OpenedAt: t0}})
	tr.Apply(domain.Event{Seq: 27, SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "ra", SessionID: "s1", State: domain.RequestPending, OpenedAt: t0}})
	if got := tr.PendingRequests(); len(got) < 2 || got[0].ID != "ra" {
		t.Fatalf("tie-break PendingRequests = %+v", got)
	}

	// Expand/collapse controls.
	if tr.IsExpanded("i2") {
		t.Fatal("default should be collapsed")
	}
	tr.ToggleExpanded("i2")
	if !tr.IsExpanded("i2") {
		t.Fatal("expected i2 expanded")
	}
	tr.SetAllExpanded(true)
	if !tr.IsExpanded("i1") {
		t.Fatal("expected all expanded")
	}
	tr.SetAllExpanded(false)
	if tr.IsExpanded("i2") {
		t.Fatal("expected all collapsed")
	}
}

func TestWorkspaceSummariesFilteringAndSlashCommands(t *testing.T) {
	now := time.Unix(2000, 0)
	sessions := []domain.SessionSnapshot{
		{ID: "s1", Agent: domain.AgentClaude, Cwd: "/home/u/a", Title: "Fix bug", Status: domain.StatusIdle, ActiveAt: now},
		{ID: "s2", Agent: domain.AgentCodex, Cwd: "/home/u/a", Title: "Pinned", Pinned: true, Status: domain.StatusRunning, ActiveAt: now.Add(-time.Hour)},
		{ID: "s3", Agent: domain.AgentNative, Cwd: "/home/u/b", Title: "Needs perm", Status: domain.StatusRunning, ActiveAt: now.Add(-2 * time.Hour)},
		{ID: "s4", Agent: domain.AgentClaude, Cwd: "/home/u/a", Title: "Old", ArchivedAt: now},
	}
	pending := []domain.Request{{ID: "r1", SessionID: "s3", State: domain.RequestPending}}

	recents := SummarizeRecentFolders(sessions, pending, []string{"/home/u/c", "/home/u/a"})
	if len(recents) != 3 {
		t.Fatalf("recents len = %d, want 3", len(recents))
	}
	// /home/u/b has pending request -> first; /home/u/a has running -> second; /home/u/c local recent -> third.
	if recents[0].Path != "/home/u/b" || recents[0].PendingRequests != 1 || recents[1].Path != "/home/u/a" || recents[1].SessionCount != 2 || recents[2].Path != "/home/u/c" {
		t.Fatalf("recents = %+v", recents)
	}

	filtered := FilterSessionsForFolder(sessions, "/home/u/a", false, "")
	if len(filtered) != 2 || filtered[0].ID != "s2" || filtered[1].ID != "s1" {
		t.Fatalf("filtered = %+v", filtered)
	}
	withArch := FilterSessionsForFolder(sessions, "/home/u/a", true, "old")
	if len(withArch) != 1 || withArch[0].ID != "s4" {
		t.Fatalf("withArch = %+v", withArch)
	}

	if got := ShortenPath("/home/u/proj/x", "/home/u"); got != "~/proj/x" {
		t.Fatalf("ShortenPath = %q", got)
	}
	if got := ShortenPath("/home/u", "/home/u"); got != "~" {
		t.Fatalf("ShortenPath home = %q", got)
	}
	if got := ShortenPath("/var/tmp", "/home/u"); got != "/var/tmp" {
		t.Fatalf("ShortenPath outside = %q", got)
	}
	if got := ShortenPath("", "/home/u"); got != "" {
		t.Fatalf("ShortenPath empty = %q", got)
	}
	if got := ShortenPath("/var/tmp/", ""); got != "/var/tmp" {
		t.Fatalf("ShortenPath no home = %q", got)
	}
	// CreatedAt fallback sorting in FilterSessionsForFolder and SummarizeRecentFolders.
	noActive := []domain.SessionSnapshot{
		{ID: "b", Cwd: "/x", CreatedAt: now},
		{ID: "a", Cwd: "/x", CreatedAt: now},
	}
	if got := FilterSessionsForFolder(noActive, "/x", false, ""); len(got) != 2 || got[0].ID != "a" {
		t.Fatalf("tie-break sessions = %+v", got)
	}
	if got := SummarizeRecentFolders(noActive, nil, []string{""}); len(got) != 1 || got[0].LastActive != now {
		t.Fatalf("SummarizeRecentFolders CreatedAt fallback = %+v", got)
	}

	cases := []struct {
		in   string
		kind LocalCommandKind
		args string
	}{
		{"/server home", CmdServer, "home"},
		{"/cd ~/proj", CmdFolder, "~/proj"},
		{"/session", CmdSession, ""},
		{"/new", CmdNew, ""},
		{"/fork", CmdFork, ""},
		{"/model opus", CmdModel, "opus"},
		{"/mode plan", CmdMode, "plan"},
		{"/rtc webrtc", CmdTransport, "webrtc"},
		{"/reconnect", CmdReconnect, ""},
		{"/expand", CmdExpand, ""},
		{"/collapse", CmdCollapse, ""},
		{"/copy", CmdCopy, ""},
		{"/diff", CmdDiff, ""},
		{"/sidebar", CmdSidebar, ""},
		{"/palette", CmdPalette, ""},
		{"/mouse", CmdMouse, ""},
		{"/help", CmdHelp, ""},
		{"/quit", CmdQuit, ""},
		{"/compact", CmdNone, ""},
		{"plain message", CmdNone, ""},
	}
	for _, tc := range cases {
		got := ParseSlashCommand(tc.in)
		if got.Kind != tc.kind || got.Args != tc.args {
			t.Errorf("ParseSlashCommand(%q) = %+v, want {%q %q}", tc.in, got, tc.kind, tc.args)
		}
	}
}

func TestTranscriptLinksDenialsInOlderClaudeHistory(t *testing.T) {
	tr := NewTranscript(domain.SessionSnapshot{ID: "s", Agent: domain.AgentClaude})
	req := &domain.Request{
		ID: "denial", SessionID: "s", TurnID: "turn", Kind: domain.RequestPermission, State: domain.RequestResolved,
		Answer: []byte(`{"Allow":false}`), Payload: []byte(`{"toolName":"Bash","input":{"command":"echo preview"}}`),
	}
	tr.ApplyInitialPage(HistoryPage{Events: []domain.Event{{Seq: 2, Type: domain.EventRequestResolved, Request: req}}})
	item := &domain.Item{
		ID: "tool", SessionID: "s", TurnID: "turn", Name: "Bash",
		Kind: domain.ItemCommand, Status: domain.ItemCompleted, Input: []byte(`{ "command": "echo preview" }`),
	}
	tr.PrependPage(HistoryPage{Events: []domain.Event{{Seq: 1, Type: domain.EventItemUpdated, Item: item}}})
	if !tr.DeniedTools()[item.ID] {
		t.Fatal("denial should follow the tool when an older page is prepended")
	}
	duplicate := *item
	duplicate.ID = "another"
	tr.Apply(domain.Event{Seq: 3, Type: domain.EventItemUpdated, Item: &duplicate})
	if len(tr.DeniedTools()) != 0 {
		t.Fatal("ambiguous legacy requests must not mark the wrong tool")
	}
	linked := *req
	linked.ItemID = item.ID
	tr.Apply(domain.Event{Seq: 4, Type: domain.EventRequestResolved, Request: &linked})
	if got := tr.DeniedTools(); len(got) != 1 || !got[item.ID] {
		t.Fatalf("explicit reference must identify one tool: %v", got)
	}
}
