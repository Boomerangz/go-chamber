package sessionio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type extraOfficeEngine struct {
	version string
	render  func(context.Context, []byte, string, string) ([]byte, error)
}

func (e extraOfficeEngine) Available() bool { return true }
func (e extraOfficeEngine) Version() string { return e.version }
func (e extraOfficeEngine) Render(ctx context.Context, data []byte, inExt, outFmt string) ([]byte, error) {
	return e.render(ctx, data, inExt, outFmt)
}

type extraOfficeCache struct {
	pdfs map[string][]byte
}

func (c *extraOfficeCache) GetPDF(s domain.SessionID, key string) ([]byte, bool) {
	b, ok := c.pdfs[string(s)+"|"+key]
	return b, ok
}
func (c *extraOfficeCache) PutPDF(s domain.SessionID, key string, data []byte) error {
	if c.pdfs == nil {
		c.pdfs = map[string][]byte{}
	}
	c.pdfs[string(s)+"|"+key] = data
	return nil
}
func (c *extraOfficeCache) SaveArtifact(_ domain.SessionID, baseName, ext string, _ []byte) (string, error) {
	return "/artifacts/" + baseName + "." + ext, nil
}

func TestOfficeDocumentsFullCoverage(t *testing.T) {
	ctx := context.Background()
	var nilDocs *OfficeDocuments
	if _, err := nilDocs.PDF(ctx, "s1", []byte("x"), ".docx"); !errors.Is(err, ErrOfficeUnavailable) {
		t.Fatalf("nil PDF = %v", err)
	}
	if _, _, err := nilDocs.Convert(ctx, "s1", []byte("x"), ".docx", "pdf", "doc"); !errors.Is(err, ErrOfficeUnavailable) {
		t.Fatalf("nil Convert = %v", err)
	}

	if !SupportsOfficeExt(".DOCX") || SupportsOfficeExt(".png") {
		t.Fatal("unexpected SupportsOfficeExt")
	}
	if !SupportsConversion(".xlsx", "pdf") || !SupportsConversion(".pptx", "odp") || SupportsConversion(".txt", "pdf") {
		t.Fatal("unexpected SupportsConversion")
	}

	cache := &extraOfficeCache{}
	block := make(chan struct{})
	started := make(chan struct{}, 2)
	docs := NewOfficeDocuments(extraOfficeEngine{
		version: "1.0",
		render: func(rctx context.Context, data []byte, _, outFmt string) ([]byte, error) {
			started <- struct{}{}
			select {
			case <-block:
				return append([]byte(outFmt+":"), data...), nil
			case <-rctx.Done():
				return nil, rctx.Err()
			}
		},
	}, cache)

	if _, err := docs.PDF(ctx, "s1", []byte("x"), ".png"); !errors.Is(err, ErrOfficeUnsupported) {
		t.Fatalf("PDF unsupported = %v", err)
	}
	if _, err := docs.PDF(ctx, "s1", nil, ".docx"); !errors.Is(err, ErrOfficeInvalid) {
		t.Fatalf("PDF empty = %v", err)
	}
	if _, err := docs.PDF(ctx, "s1", make([]byte, MaxOfficeInputBytes+1), ".docx"); !errors.Is(err, ErrOfficeTooLarge) {
		t.Fatalf("PDF too large = %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		_, err := docs.PDF(cctx, "s1", []byte("doc1"), ".docx")
		errCh <- err
	}()
	<-started
	cancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("PDF cancel = %v", err)
	}

	close(block)
	out, err := docs.PDF(ctx, "s1", []byte("doc2"), ".docx")
	if err != nil || string(out) != "pdf:doc2" {
		t.Fatalf("PDF render = %q, %v", out, err)
	}
	out2, err := docs.PDF(ctx, "s1", []byte("doc2"), ".docx")
	if err != nil || string(out2) != "pdf:doc2" {
		t.Fatalf("PDF cached = %q, %v", out2, err)
	}

	if _, _, err := docs.Convert(ctx, "s1", []byte("x"), ".png", "pdf", "a"); !errors.Is(err, ErrOfficeUnsupported) {
		t.Fatalf("Convert unsupported = %v", err)
	}
	if _, _, err := docs.Convert(ctx, "s1", nil, ".docx", "pdf", "a"); !errors.Is(err, ErrOfficeInvalid) {
		t.Fatalf("Convert empty = %v", err)
	}
	if _, _, err := docs.Convert(ctx, "s1", make([]byte, MaxOfficeInputBytes+1), ".docx", "pdf", "a"); !errors.Is(err, ErrOfficeTooLarge) {
		t.Fatalf("Convert too large = %v", err)
	}
	noCache := NewOfficeDocuments(extraOfficeEngine{
		version: "1.0",
		render:  func(context.Context, []byte, string, string) ([]byte, error) { return []byte("ok"), nil },
	}, nil)
	if _, _, err := noCache.Convert(ctx, "s1", []byte("x"), ".docx", "pdf", "a"); !errors.Is(err, ErrOfficeFailed) {
		t.Fatalf("Convert nil cache = %v", err)
	}
	if _, _, err := docs.Recalculate(ctx, "s1", []byte("x"), ".docx", "xlsx", "sheet"); !errors.Is(err, ErrOfficeUnsupported) {
		t.Fatalf("Recalculate docx = %v", err)
	}
	path, size, err := docs.Recalculate(ctx, "s1", []byte("sheet"), ".xlsx", "xlsx", "budget")
	if err != nil || path != "/artifacts/budget.xlsx" || size == 0 {
		t.Fatalf("Recalculate ok = %q %d %v", path, size, err)
	}
}

func TestProjectTrajectoryAllEventBranches(t *testing.T) {
	if got := projectTrajectory(nil); len(got) != 0 {
		t.Fatalf("empty trajectory = %+v", got)
	}
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	exitZero := 0
	events := []domain.Event{
		{Seq: 1, Type: domain.EventTurnStarted, At: t0},
		{Seq: 2, Type: domain.EventItemUpdated, At: t0.Add(time.Second), Item: &domain.Item{
			ID: "tool-1", Kind: domain.ItemToolCall, Name: "bash", AgentID: "a1", Status: domain.ItemStatus("running"),
			Input: json.RawMessage(`{"cmd":"ls"}`), Path: "a.go", Diff: "+hi",
		}},
		{Seq: 3, Type: domain.EventItemUpdated, At: t0.Add(2 * time.Second), Item: &domain.Item{
			ID: "tool-1", Kind: domain.ItemToolCall, Name: "bash", Status: domain.ItemCompleted,
			Text: "ok", ExitCode: &exitZero,
		}},
		{Seq: 4, Type: domain.EventTextDelta, At: t0.Add(3 * time.Second), Delta: &domain.Delta{ItemID: "msg-1", Text: "hello "}},
		{Seq: 5, Type: domain.EventTextDelta, At: t0.Add(4 * time.Second), Delta: &domain.Delta{ItemID: "msg-1", Text: "world"}},
		{Seq: 6, Type: domain.EventRequestOpened, At: t0.Add(5 * time.Second), Request: &domain.Request{ID: "req-1", Title: "Allow?", OpenedAt: t0.Add(5 * time.Second)}},
		{Seq: 7, Type: domain.EventRequestResolved, At: t0.Add(7 * time.Second), Request: &domain.Request{ID: "req-1"}},
		{Seq: 8, Type: domain.EventUsage, At: t0.Add(8 * time.Second), Usage: &domain.Usage{InputTokens: 100, OutputTokens: 50, TotalTokens: 150, CostUSD: 0.01}},
		{Seq: 9, Type: domain.EventTurnEnded, At: t0.Add(10 * time.Second), Result: &domain.TurnResult{InputTokens: 120, OutputTokens: 60, CostUSD: 0.02}},
		{Seq: 10, Type: domain.EventTurnStarted, At: t0.Add(11 * time.Second)},
		{Seq: 11, Type: domain.EventTurnEnded, At: t0.Add(12 * time.Second), Result: &domain.TurnResult{Stopped: true}},
		{Seq: 12, Type: domain.EventTurnStarted, At: t0.Add(13 * time.Second)},
		{Seq: 13, Type: domain.EventTurnEnded, At: t0.Add(14 * time.Second), Result: &domain.TurnResult{InterruptionReason: domain.ExitServerRestart}},
		{Seq: 14, Type: domain.EventTurnStarted, At: t0.Add(15 * time.Second)},
		{Seq: 15, Type: domain.EventTurnEnded, At: t0.Add(16 * time.Second), Result: &domain.TurnResult{IsError: true, Error: "boom"}},
	}
	turns := projectTrajectory(events)
	if len(turns) != 4 {
		t.Fatalf("turns len = %d, want 4", len(turns))
	}
	if turns[0].Status != "completed" || turns[1].Status != "stopped" || turns[2].Status != "interrupted" || turns[3].Status != "failed" {
		t.Fatalf("turn statuses = %q %q %q %q", turns[0].Status, turns[1].Status, turns[2].Status, turns[3].Status)
	}
	if turns[0].DurationMs == nil || *turns[0].DurationMs != 10000 || len(turns[0].Records) != 3 {
		t.Fatalf("turn 0 = %+v", turns[0])
	}
}

func TestSessionExportExtraAndDecodeErrors(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"root-1":  {ID: "root-1", Agent: domain.AgentNative, Cwd: "/repo", Title: "Root", CreatedAt: now},
			"child-1": {ID: "child-1", ParentID: "root-1", Agent: domain.AgentNative, Cwd: "/repo", Title: "Child", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"root-1": {
				{Seq: 1, SessionID: "root-1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "hi"}},
				{Seq: 2, SessionID: "root-1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "hello"}},
			},
			"child-1": {
				{Seq: 1, SessionID: "child-1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u2", Kind: domain.ItemUserMessage, Text: "sub"}},
			},
		},
	}

	exp := NewSessionExport(repos, repos, repos, nil, func() time.Time { return now }).WithFeedback(fakeExportFeedback{
		entries: []domain.FeedbackEntry{{ItemID: "a1", Target: domain.FeedbackMessage, Rating: domain.RatingUp}},
	})

	if _, err := exp.Plan(ctx, ""); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("Plan empty = %v", err)
	}
	var md bytes.Buffer
	if err := exp.ExportMarkdown(ctx, "root-1", &md); err != nil || !strings.Contains(md.String(), "Root") {
		t.Fatalf("ExportMarkdown = %v, %q", err, md.String())
	}
	var zbuf bytes.Buffer
	if err := exp.ExportZIP(ctx, "root-1", true, &zbuf); err != nil || zbuf.Len() == 0 {
		t.Fatalf("ExportZIP = %v len=%d", err, zbuf.Len())
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := exp.ExportZIP(cctx, "root-1", false, &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExportZIP canceled = %v", err)
	}
	if _, err := DecodeSessionLog(strings.NewReader("")); err == nil {
		t.Fatal("expected empty log decode error")
	}
	if _, err := DecodeSessionLog(strings.NewReader("not-json\n")); err == nil {
		t.Fatal("expected invalid json decode error")
	}
}

type fakeTrajReader struct {
	starts []domain.Seq
	events []domain.Event
}

func (r fakeTrajReader) TurnStartSeqs(context.Context, domain.SessionID, domain.Seq, int) ([]domain.Seq, error) {
	return r.starts, nil
}
func (r fakeTrajReader) ReadEvents(_ context.Context, _ domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range r.events {
		if ev.Seq > after {
			out = append(out, ev)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (r fakeTrajReader) ReadEventsBefore(_ context.Context, _ domain.SessionID, before domain.Seq, _ int) ([]domain.Event, error) {
	var out []domain.Event
	for _, ev := range r.events {
		if before == 0 || ev.Seq < before {
			out = append(out, ev)
		}
	}
	return out, nil
}

type fakeExportAttachFiles struct {
	data map[string][]byte
}

func (f fakeExportAttachFiles) ReadAttachment(_ context.Context, _ domain.SessionID, _, id string) (io.ReadCloser, int64, error) {
	b, ok := f.data[id]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func TestTrajectoryGetAndExportAttachments(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", CreatedAt: now},
			"s2": {ID: "s2", Agent: domain.AgentNative, Cwd: "/repo", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, SessionID: "s1", Type: domain.EventTurnStarted, At: now},
				{Seq: 2, SessionID: "s1", Type: domain.EventTextDelta, At: now, Delta: &domain.Delta{ItemID: "m1", Text: "a"}},
				{Seq: 3, SessionID: "s1", Type: domain.EventTextDelta, At: now, Delta: &domain.Delta{ItemID: "m1", Text: "b"}},
				{Seq: 4, SessionID: "s1", Type: domain.EventTurnEnded, At: now},
				{Seq: 5, SessionID: "s1", Type: domain.EventTurnStarted, At: now},
				{Seq: 6, SessionID: "s1", Type: domain.EventItemUpdated, At: now, Item: &domain.Item{
					ID: "u1", Kind: domain.ItemUserMessage, Text: "see image",
					Images: []string{"img1", "img2"},
				}},
				{Seq: 7, SessionID: "s1", Type: domain.EventTurnEnded, At: now},
			},
		},
	}

	tr := NewTrajectory(repos, fakeTrajReader{starts: []domain.Seq{5, 1}, events: repos.events["s1"]}, repos)
	if _, err := tr.Get(ctx, "missing", 0, 10); err == nil {
		t.Fatal("expected missing session error")
	}
	if p, err := tr.Get(ctx, "s2", 0, 0); err != nil || len(p.Turns) != 0 || p.LastSeq != 0 {
		t.Fatalf("empty trajectory = %+v, %v", p, err)
	}
	page, err := tr.Get(ctx, "s1", 0, 1)
	if err != nil || !page.HasMore || len(page.Turns) != 1 {
		t.Fatalf("paged trajectory = %+v, %v", page, err)
	}
	// ExportZIP with both existing and missing attachment files.
	exp := NewSessionExport(repos, repos, repos, fakeExportAttachFiles{data: map[string][]byte{"img1": []byte("PNGDATA")}}, func() time.Time { return now })
	var zb bytes.Buffer
	if err := exp.ExportZIP(ctx, "s1", false, &zb); err != nil || zb.Len() == 0 {
		t.Fatalf("ExportZIP with attachments = %v len=%d", err, zb.Len())
	}
}

func TestSessionMessagesRefsAndTrajectoryEdges(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// SessionMessages validation, self-send, missing target, happy send, and rate limit.
	targets := &fakeMsgTargets{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle},
			"s2": {ID: "s2", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle},
			"s3": {ID: "s3", Agent: domain.AgentNative, Cwd: "/repo", ArchivedAt: now},
		},
	}
	sm := NewSessionMessages(targets, nil, func() time.Time { return now })
	if _, err := sm.Send(ctx, "s1", "s1", "hi"); err == nil {
		t.Fatal("expected self-send error")
	}
	if _, err := sm.Send(ctx, "s1", "missing", "hi"); err == nil {
		t.Fatal("expected missing target error")
	}
	if _, err := sm.Send(ctx, "s1", "s3", "hi"); err == nil {
		t.Fatal("expected archived target error")
	}
	if _, err := sm.Send(ctx, "s1", "s2", strings.Repeat("x", maxSessionMessageBytes+1)); err == nil {
		t.Fatal("expected oversized message error")
	}
	var rateErr error
	for range 12 {
		if _, err := sm.Send(ctx, "s1", "s2", "hello"); err != nil {
			rateErr = err
			break
		}
	}
	if rateErr == nil {
		t.Fatal("expected rate limit error")
	}

	// Trajectory Get: limit > maxTrajectoryTurns + nil fields in events skipped cleanly.
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, Type: domain.EventTextDelta},
				{Seq: 2, Type: domain.EventItemUpdated},
				{Seq: 3, Type: domain.EventRequestOpened},
				{Seq: 4, Type: domain.EventRequestResolved},
				{Seq: 5, Type: domain.EventRequestOpened, At: now, Request: &domain.Request{ID: "r1", Title: "Ask"}},
				{Seq: 6, Type: domain.EventRequestResolved, At: now.Add(time.Second), Request: &domain.Request{ID: "r1"}},
			},
		},
	}
	tr := NewTrajectory(repos, fakeTrajReader{starts: nil, events: repos.events["s1"]}, repos)
	if p, err := tr.Get(ctx, "s1", 0, maxTrajectoryTurns+10); err != nil || len(p.Turns) != 1 {
		t.Fatalf("Trajectory Get no-starts = %+v, %v", p, err)
	}

	// SessionReferences Candidates + error cases.
	refs := NewSessionReferences(repos, repos, repos)
	if cands, err := refs.Candidates(ctx, "s1", "", 10); err != nil || len(cands) != 0 {
		t.Fatalf("Candidates single session = %+v, %v", cands, err)
	}
	repos.sessions["s2"] = domain.SessionSnapshot{ID: "s2", Agent: domain.AgentNative, Cwd: "/repo", Title: "Alpha Feature", ActiveAt: now}
	repos.sessions["s3"] = domain.SessionSnapshot{ID: "s3", Agent: domain.AgentNative, Cwd: "/other", Title: "Beta Other", ArchivedAt: now}
	if cands, err := refs.Candidates(ctx, "s1", "alpha", 5); err != nil || len(cands) != 1 {
		t.Fatalf("Candidates filtered = %+v, %v", cands, err)
	}
	if _, err := refs.Resolve(ctx, "s1", []domain.SessionRef{{ID: "s1"}}); err == nil {
		t.Fatal("expected self-reference error")
	}
}

func TestSessionLogRoundTripAndExportMissingSession(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	snap := domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", Title: "LogTest", CreatedAt: now}
	events := []domain.Event{
		{Seq: 1, SessionID: "s1", Type: domain.EventTurnStarted, At: now},
		{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, At: now, Item: &domain.Item{ID: "u1", Kind: domain.ItemUserMessage, Text: "hi"}},
	}
	fb := domain.FeedbackEntry{SessionID: "s1", Target: domain.FeedbackSession, Rating: domain.RatingUp, Note: "great"}
	var buf bytes.Buffer
	if err := EncodeSessionLog(&buf, snap, events, now, fb); err != nil {
		t.Fatalf("EncodeSessionLog = %v", err)
	}
	dec, err := DecodeSessionLog(&buf)
	if err != nil || dec.Header.Session.ID != "s1" || len(dec.Events) != 2 || len(dec.Header.Feedback) != 1 {
		t.Fatalf("DecodeSessionLog = %+v, %v", dec, err)
	}
	// ExportMarkdown & ExportZIP on missing session fail cleanly.
	repos := &fakeExportRepos{sessions: map[domain.SessionID]domain.SessionSnapshot{}}
	exp := NewSessionExport(repos, repos, repos, nil, func() time.Time { return now })
	if err := exp.ExportMarkdown(ctx, "missing", &bytes.Buffer{}); err == nil {
		t.Fatal("expected ExportMarkdown missing error")
	}
	if err := exp.ExportZIP(ctx, "missing", false, &bytes.Buffer{}); err == nil {
		t.Fatal("expected ExportZIP missing error")
	}
}

func TestSessionRefsAndExportErrorEdges(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repos := &fakeExportRepos{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/repo", CreatedAt: now},
			"s2": {ID: "s2", Agent: domain.AgentNative, Cwd: "/repo", CreatedAt: now},
		},
		events: map[domain.SessionID][]domain.Event{
			"s1": {
				{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{
					ID: "u1", Kind: domain.ItemUserMessage, Text: "hi",
					Images: []string{"huge"},
				}},
			},
		},
	}
	refs := NewSessionReferences(repos, repos, repos)
	// Resolve missing session, duplicate session, and empty-history session.
	if _, err := refs.Resolve(ctx, "s1", []domain.SessionRef{{ID: "missing"}}); err == nil {
		t.Fatal("expected missing ref error")
	}
	if _, err := refs.Resolve(ctx, "s1", []domain.SessionRef{{ID: "s2"}, {ID: "s2"}}); err != nil {
		t.Fatalf("Resolve duplicate ref = %v", err)
	}
	if _, err := refs.Resolve(ctx, "s1", []domain.SessionRef{{ID: "s2"}}); err != nil {
		t.Fatalf("Resolve empty-events session = %v", err)
	}
	// Oversized attachment skipped with missing manifest entry.
	exp := NewSessionExport(repos, repos, repos, oversizedAttachReader{}, func() time.Time { return now })
	var zb bytes.Buffer
	if err := exp.ExportZIP(ctx, "s1", false, &zb); err != nil || zb.Len() == 0 {
		t.Fatalf("ExportZIP oversized attach = %v len=%d", err, zb.Len())
	}
}

type oversizedAttachReader struct{}

func (oversizedAttachReader) ReadAttachment(context.Context, domain.SessionID, string, string) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("x")), exportMaxAttachmentByte + 1, nil
}
