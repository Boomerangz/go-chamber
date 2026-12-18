package sessionio

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeExportRepos struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	events   map[domain.SessionID][]domain.Event
	files    map[string][]byte // "kind/session/id" -> bytes
}

func (f *fakeExportRepos) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (f *fakeExportRepos) List(_ context.Context) ([]domain.SessionSnapshot, error) {
	var out []domain.SessionSnapshot
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeExportRepos) LastSeq(id domain.SessionID) domain.Seq {
	evs := f.events[id]
	if len(evs) == 0 {
		return 0
	}
	return evs[len(evs)-1].Seq
}

func (f *fakeExportRepos) ReadEvents(_ context.Context, id domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range f.events[id] {
		if ev.Seq > after {
			out = append(out, ev)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeExportRepos) ReadAttachment(_ context.Context, sid domain.SessionID, kind, id string) (io.ReadCloser, int64, error) {
	key := kind + "/" + string(sid) + "/" + id
	b, ok := f.files[key]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func TestSessionExportZIPAndMarkdown(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"root": {ID: "root", Agent: domain.AgentNative, Cwd: "/tmp/p", Title: "Root", CreatedAt: now},
			"sub1": {ID: "sub1", ParentID: "root", Agent: domain.AgentNative, Cwd: "/tmp/p", Title: "Child", CreatedAt: now},
			"fork": {ID: "fork", ForkOf: "root", Agent: domain.AgentNative, Cwd: "/tmp/p", Title: "Fork", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"root": {
				{Seq: 1, SessionID: "root", Type: domain.EventTurnStarted},
				{Seq: 2, SessionID: "root", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "u1", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "check `code`",
					Images: []string{"img1.png", "missing.png"},
				}},
				{Seq: 3, SessionID: "root", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "t1", Kind: domain.ItemCommand, Name: "bash", Input: []byte(`{"command":"ls"}`), Text: "main.go", Status: domain.ItemCompleted,
				}},
				{Seq: 4, SessionID: "root", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "a1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "```go\nfmt.Println(1)",
				}},
				{Seq: 5, SessionID: "root", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "```go\nfmt.Println(1)"}},
			},
			"sub1": {
				{Seq: 1, SessionID: "sub1", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "sa1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "sub reply",
				}},
			},
		},
		files: map[string][]byte{
			"images/root/img1.png": []byte("PNGDATA"),
		},
	}

	exp := NewSessionExport(repo, repo, repo, repo, func() time.Time { return now })

	if _, err := exp.Plan(context.Background(), "missing"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("expected app.ErrSessionNotFound, got %v", err)
	}

	// Markdown export checks unclosed fence closing & blockquote
	var mdBuf bytes.Buffer
	if err := exp.ExportMarkdown(context.Background(), "root", &mdBuf); err != nil {
		t.Fatalf("ExportMarkdown: %v", err)
	}
	md := mdBuf.String()
	if !strings.Contains(md, "# Root") || !strings.Contains(md, "> check `code`") || !strings.Contains(md, "<details>") || !strings.HasSuffix(md, "```\n") {
		t.Fatalf("unexpected markdown:\n%s", md)
	}

	// ZIP export checks root, subagent, attachment, missing report, and fork exclusion
	var zipBuf bytes.Buffer
	if err := exp.ExportZIP(context.Background(), "root", true, &zipBuf); err != nil {
		t.Fatalf("ExportZIP: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	names := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		names[f.Name] = string(b)
	}
	for _, want := range []string{
		"session.jsonl",
		"transcript.md",
		"subagents/sub1/session.jsonl",
		"subagents/sub1/transcript.md",
		"attachments/images/root/img1.png",
		"attachments-missing.txt",
	} {
		if _, ok := names[want]; !ok {
			t.Fatalf("missing zip entry %q; got %v", want, names)
		}
	}
	if _, ok := names["subagents/fork/session.jsonl"]; ok {
		t.Fatalf("fork session must not be included in subagents")
	}
	if names["attachments/images/root/img1.png"] != "PNGDATA" {
		t.Fatalf("unexpected attachment bytes: %q", names["attachments/images/root/img1.png"])
	}
	if !strings.Contains(names["attachments-missing.txt"], "missing.png") {
		t.Fatalf("expected missing.png in attachments-missing.txt, got %q", names["attachments-missing.txt"])
	}
}

func TestSessionMarkdownRendersErrorPlanAndDiff(t *testing.T) {
	snap := domain.SessionSnapshot{ID: "s1", Title: "Demo", Agent: domain.AgentNative}
	events := []domain.Event{
		{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "fix it"}},
		{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "p1", Kind: domain.ItemPlan, Text: "1. Edit main.go"}},
		{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "f1", Kind: domain.ItemFileChange, Path: "main.go", Diff: "+hello\n-world"}},
		{Seq: 4, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "e1", Kind: domain.ItemError, Status: domain.ItemFailed, Text: "compile failed"}},
	}
	md := SessionMarkdown(snap, events)
	for _, want := range []string{"<summary>Plan</summary>", "1. Edit main.go", "```diff\n+hello\n-world\n```", "> **Error**: compile failed"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected markdown to contain %q, got:\n%s", want, md)
		}
	}
}
