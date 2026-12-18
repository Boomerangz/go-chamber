package sessionio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeWorkspaceFS struct {
	list WorkspaceList
	err  error
	data string
}

func (f *fakeWorkspaceFS) List(_ context.Context, _, rel string, opts WorkspaceListOptions) (WorkspaceList, error) {
	if f.err != nil {
		return WorkspaceList{}, f.err
	}
	out := f.list
	out.Path = rel
	return out, nil
}

func (f *fakeWorkspaceFS) Open(_ context.Context, _, _ string) (io.ReadCloser, int64, error) {
	if f.err != nil {
		return nil, 0, f.err
	}
	return io.NopCloser(strings.NewReader(f.data)), int64(len(f.data)), nil
}

func TestWorkspaceBrowserListOpenAndClassify(t *testing.T) {
	ctx := context.Background()
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1":   {ID: "s1", Cwd: "/proj"},
			"gone": {ID: "gone", Cwd: "/gone", FolderGone: true},
		},
	}
	wfs := &fakeWorkspaceFS{data: "hello"}
	wb := NewWorkspaceBrowser(repos, wfs)

	if _, err := wb.List(ctx, "missing", "", WorkspaceListOptions{}); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("missing session list = %v", err)
	}
	if _, err := wb.List(ctx, "gone", "", WorkspaceListOptions{}); !errors.Is(err, domain.ErrFolderGone) {
		t.Fatalf("gone session list = %v", err)
	}
	for _, bad := range []string{"/abs", "../escape", "a/../../b", "bad\\path", "bad\x00path"} {
		if _, err := wb.List(ctx, "s1", bad, WorkspaceListOptions{}); !errors.Is(err, ErrWorkspaceOutside) {
			t.Fatalf("bad rel %q = %v", bad, err)
		}
	}
	list, err := wb.List(ctx, "s1", ".", WorkspaceListOptions{Limit: 99999})
	if err != nil || list.Entries == nil {
		t.Fatalf("list . = %+v, %v", list, err)
	}
	list, err = wb.List(ctx, "s1", "sub/./dir", WorkspaceListOptions{})
	if err != nil || list.Path != "sub/dir" {
		t.Fatalf("list sub/dir = %+v, %v", list, err)
	}
	wfs.err = ErrWorkspaceNotDir
	if _, err := wb.List(ctx, "s1", "a", WorkspaceListOptions{}); !errors.Is(err, ErrWorkspaceNotDir) {
		t.Fatalf("fs err = %v", err)
	}
	wfs.err = nil

	if _, _, _, err := wb.Open(ctx, "missing", "a.go"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("open missing = %v", err)
	}
	if _, _, _, err := wb.Open(ctx, "gone", "a.go"); !errors.Is(err, domain.ErrFolderGone) {
		t.Fatalf("open gone = %v", err)
	}
	if _, _, _, err := wb.Open(ctx, "s1", ""); !errors.Is(err, ErrWorkspaceNotRegular) {
		t.Fatalf("open empty = %v", err)
	}
	if _, _, _, err := wb.Open(ctx, "s1", "../x"); !errors.Is(err, ErrWorkspaceOutside) {
		t.Fatalf("open outside = %v", err)
	}
	rc, size, preview, err := wb.Open(ctx, "s1", "docs/README.md")
	if err != nil || size != 5 || preview != "markdown" {
		t.Fatalf("open ok = %d %q %v", size, preview, err)
	}
	_ = rc.Close()

	wfs.err = ErrWorkspaceNotFound
	if _, _, _, err := wb.Open(ctx, "s1", "missing.go"); !errors.Is(err, ErrWorkspaceNotFound) {
		t.Fatalf("open fs err = %v", err)
	}

	cases := map[string]string{
		"a.md":       "markdown",
		"a.png":      "image",
		"a.pdf":      "pdf",
		"a.html":     "html",
		"a.docx":     "office",
		"a.go":       "code",
		"Makefile":   "code",
		"Dockerfile": "code",
		"a.bin":      "binary",
	}
	for path, want := range cases {
		if got := ClassifyWorkspacePreview(path); got != want {
			t.Errorf("ClassifyWorkspacePreview(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestFitRefBudgetAndTruncateUTF8(t *testing.T) {
	p := refPayload{
		SessionID: "s1",
		Label:     "Test",
		Conversation: []refMessage{
			{Role: "user", Text: strings.Repeat("a", 200)},
			{Role: "assistant", Text: strings.Repeat("б", 200)},
		},
	}
	// Tight budget drops oldest message and truncates remaining UTF-8 head+tail.
	fit, err := fitRefBudget(p, 260)
	if err != nil || !fit.Truncated || fit.OmittedMessages < 1 {
		t.Fatalf("fit tight = %+v, %v", fit, err)
	}
	// Very tight budget drops even the single remaining message.
	fit2, err := fitRefBudget(p, 150)
	if err != nil || len(fit2.Conversation) != 0 || !fit2.Truncated {
		t.Fatalf("fit drop-all = %+v, %v", fit2, err)
	}
	// Impossibly tiny budget returns ErrSessionReferenceBudget.
	if _, err := fitRefBudget(p, 10); !errors.Is(err, ErrSessionReferenceBudget) {
		t.Fatalf("tiny budget err = %v", err)
	}
	// Short string doesn't truncate.
	if s, omitted := truncateUTF8HeadTail("short", 100); s != "short" || omitted != 0 {
		t.Fatalf("short truncate = %q, %d", s, omitted)
	}
}

type fakeAgentPageReader struct {
	pages []domain.AgentPage
	err   error
}

func (f fakeAgentPageReader) ListAgentPages(_ context.Context, _ domain.SessionID) ([]domain.AgentPage, error) {
	return f.pages, f.err
}

func TestSessionExportAgentPagesAndMarkdownEdgeCases(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Title: "Demo", Agent: domain.AgentNative, Cwd: "/proj", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, SessionID: "s1", Type: domain.EventTurnStarted},
				{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i1", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "hi"}},
				{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i2", Kind: domain.ItemReasoning, Status: domain.ItemCompleted, Text: "thinking"}},
				{Seq: 4, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i3", Kind: domain.ItemToolCall, Status: domain.ItemCompleted, Name: "read", Text: "ok"}},
				{Seq: 5, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i4", Kind: domain.ItemCommand, Status: domain.ItemCompleted, Name: "ls", Text: "a.go"}},
				{Seq: 6, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i5", Kind: domain.ItemFileChange, Status: domain.ItemCompleted, Path: "a.go", Diff: "+x"}},
				{Seq: 7, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i6", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "done"}},
				{Seq: 8, SessionID: "s1", Type: domain.EventTurnEnded},
			},
		},
	}
	exp := NewSessionExport(repos, repos, repos, nil, nil).
		WithAgentPages(fakeAgentPageReader{pages: []domain.AgentPage{{ID: "p1", SessionID: "s1", Title: "Chart"}}})

	if _, err := exp.Plan(ctx, "missing"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("plan missing = %v", err)
	}
	var md bytes.Buffer
	if err := exp.ExportMarkdown(ctx, "s1", &md); err != nil {
		t.Fatalf("ExportMarkdown: %v", err)
	}
	if !strings.Contains(md.String(), "Demo") || !strings.Contains(md.String(), "done") {
		t.Fatalf("unexpected md: %s", md.String())
	}
	var zb bytes.Buffer
	if err := exp.ExportZIP(ctx, "s1", true, &zb); err != nil {
		t.Fatalf("ExportZIP: %v", err)
	}
	if zb.Len() == 0 {
		t.Fatal("empty zip")
	}
	if got := sanitizeZIPSegment("..//weird:name"); got != "" {
		t.Fatalf("sanitizeZIPSegment traversal = %q, want empty", got)
	}
	if got := sanitizeZIPSegment("ok-name_1"); got != "ok-name_1" {
		t.Fatalf("sanitizeZIPSegment valid = %q", got)
	}

	if clipped, trunc, _ := clipTrajectoryText(strings.Repeat("x", 100000)); !trunc || len(clipped) == 0 {
		t.Fatalf("clipTrajectoryText len = %d trunc=%v", len(clipped), trunc)
	}
	if _, err := DecodeSessionLog(strings.NewReader("not-json\n")); err == nil {
		t.Fatal("expected decode error")
	}
}

type fakeOfficeTextExtractor struct{}

func (fakeOfficeTextExtractor) Supports(ext string) bool { return ext == ".docx" }
func (fakeOfficeTextExtractor) Extract(data []byte, _ string, _ int) (string, error) {
	return "extracted:" + string(data), nil
}

type fakeExportFeedback struct {
	entries []domain.FeedbackEntry
	err     error
}

func (f fakeExportFeedback) List(_ context.Context, _ domain.SessionID) ([]domain.FeedbackEntry, error) {
	return f.entries, f.err
}

func TestOfficeTextExtractorConvertAndSessionExportFeedback(t *testing.T) {
	ctx := context.Background()
	docs := NewOfficeDocuments(nil, nil)
	if docs.SupportsText(".docx") {
		t.Fatal("expected false before WithTextExtractor")
	}
	if _, err := docs.ExtractText([]byte("abc"), ".docx", 100); !errors.Is(err, ErrOfficeUnavailable) {
		t.Fatalf("ExtractText nil extractor = %v", err)
	}
	docs.WithTextExtractor(fakeOfficeTextExtractor{})
	if !docs.SupportsText(".docx") || docs.SupportsText(".txt") {
		t.Fatal("unexpected SupportsText")
	}
	got, err := docs.ExtractText([]byte("hi"), ".docx", 100)
	if err != nil || got != "extracted:hi" {
		t.Fatalf("ExtractText = %q, %v", got, err)
	}
	for _, tc := range []struct {
		in, out string
		want    bool
	}{
		{".docx", "pdf", true},
		{".xlsx", "ods", true},
		{".pptx", "pdf", true},
		{".txt", "pdf", false},
	} {
		if SupportsConversion(tc.in, tc.out) != tc.want {
			t.Errorf("SupportsConversion(%q, %q) = %v, want %v", tc.in, tc.out, !tc.want, tc.want)
		}
	}
	if _, _, err := docs.Convert(ctx, "s1", []byte("x"), ".docx", "a.docx", "pdf"); !errors.Is(err, ErrOfficeUnavailable) {
		t.Fatalf("Convert nil engine = %v", err)
	}

	// SessionExport WithFeedback populates feedback in both markdown and ZIP.
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Title: "WithFB", Agent: domain.AgentNative, Cwd: "/proj", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "answer"}},
			},
		},
	}
	fb := fakeExportFeedback{entries: []domain.FeedbackEntry{
		{SessionID: "s1", Target: domain.FeedbackMessage, ItemID: "a1", Rating: domain.RatingUp, Note: "clear"},
		{SessionID: "s1", Target: domain.FeedbackSession, Rating: domain.RatingDown, Note: "slow"},
	}}
	exp := NewSessionExport(repos, repos, repos, nil, func() time.Time { return now }).WithFeedback(fb)
	var md bytes.Buffer
	if err := exp.ExportMarkdown(ctx, "s1", &md); err != nil {
		t.Fatalf("ExportMarkdown with feedback: %v", err)
	}
	var zb bytes.Buffer
	if err := exp.ExportZIP(ctx, "s1", false, &zb); err != nil {
		t.Fatalf("ExportZIP with feedback: %v", err)
	}

	// SessionMessages default config & validation.
	sm := NewSessionMessages(&fakeMsgTargets{sessions: map[domain.SessionID]domain.SessionSnapshot{}}, nil, nil)
	if _, err := sm.Send(ctx, "a", "b", " "); err == nil {
		t.Fatal("expected empty message error")
	}
}
