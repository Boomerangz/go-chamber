package sessionio

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	exportPageSize          = 500
	exportMaxSessions       = 200
	exportMaxAttachmentByte = 256 << 20 // 256 MiB
)

type SessionSnapshotReader interface {
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	List(ctx context.Context) ([]domain.SessionSnapshot, error)
}

type SessionLogPageReader interface {
	ReadEvents(ctx context.Context, session domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error)
}

type SessionLastSeqReader interface {
	LastSeq(session domain.SessionID) domain.Seq
}

type SessionAttachmentReader interface {
	ReadAttachment(ctx context.Context, session domain.SessionID, kind, id string) (io.ReadCloser, int64, error)
}

type ExportFeedbackReader interface {
	List(ctx context.Context, session domain.SessionID) ([]domain.FeedbackEntry, error)
}

type ExportAgentPageReader interface {
	ListAgentPages(ctx context.Context, session domain.SessionID) ([]domain.AgentPage, error)
}

type SessionExport struct {
	sessions   SessionSnapshotReader
	pages      SessionLogPageReader
	lastSeq    SessionLastSeqReader
	files      SessionAttachmentReader
	feedback   ExportFeedbackReader
	agentPages ExportAgentPageReader
	now        func() time.Time
}

func (e *SessionExport) WithFeedback(repo ExportFeedbackReader) *SessionExport {
	e.feedback = repo
	return e
}

func (e *SessionExport) WithAgentPages(repo ExportAgentPageReader) *SessionExport {
	e.agentPages = repo
	return e
}

func NewSessionExport(
	sessions SessionSnapshotReader,
	pages SessionLogPageReader,
	lastSeq SessionLastSeqReader,
	files SessionAttachmentReader,
	now func() time.Time,
) *SessionExport {
	if now == nil {
		now = time.Now
	}
	return &SessionExport{
		sessions: sessions,
		pages:    pages,
		lastSeq:  lastSeq,
		files:    files,
		now:      now,
	}
}

func (e *SessionExport) Plan(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	if id == "" {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return e.sessions.Get(ctx, id)
}

func (e *SessionExport) ExportMarkdown(ctx context.Context, id domain.SessionID, w io.Writer) error {
	snap, err := e.Plan(ctx, id)
	if err != nil {
		return err
	}
	events, err := e.readAllEvents(ctx, id)
	if err != nil {
		return err
	}
	var fb []domain.FeedbackEntry
	if e.feedback != nil {
		fb, _ = e.feedback.List(ctx, id)
	}
	_, err = io.WriteString(w, SessionMarkdown(snap, events, fb...))
	return err
}

func (e *SessionExport) ExportZIP(ctx context.Context, id domain.SessionID, includeSubagents bool, w io.Writer) error {
	root, err := e.Plan(ctx, id)
	if err != nil {
		return err
	}
	tree := []domain.SessionSnapshot{root}
	if includeSubagents {
		all, err := e.sessions.List(ctx)
		if err != nil {
			return err
		}
		tree = collectSubagentTree(root, all, exportMaxSessions)
	}

	zw := zip.NewWriter(w)
	now := e.now().UTC()
	var missing []string
	var totalAttachBytes int64
	seenAttach := make(map[string]bool)

	for i, snap := range tree {
		if err := ctx.Err(); err != nil {
			_ = zw.Close()
			return err
		}
		prefix := ""
		if i > 0 {
			safeID := sanitizeZIPSegment(string(snap.ID))
			if safeID == "" {
				continue
			}
			prefix = "subagents/" + safeID + "/"
		}
		events, err := e.readAllEvents(ctx, snap.ID)
		if err != nil {
			_ = zw.Close()
			return err
		}

		var fb []domain.FeedbackEntry
		if e.feedback != nil {
			fb, _ = e.feedback.List(ctx, snap.ID)
		}
		if err := writeZIPEntry(zw, prefix+"session.jsonl", now, func(ew io.Writer) error {
			return EncodeSessionLog(ew, snap, events, now, fb...)
		}); err != nil {
			_ = zw.Close()
			return err
		}
		if err := writeZIPEntry(zw, prefix+"transcript.md", now, func(ew io.Writer) error {
			_, werr := io.WriteString(ew, SessionMarkdown(snap, events, fb...))
			return werr
		}); err != nil {
			_ = zw.Close()
			return err
		}
		if e.agentPages != nil {
			if apList, apErr := e.agentPages.ListAgentPages(ctx, snap.ID); apErr == nil && len(apList) > 0 {
				type exportPageMeta struct {
					ID              string                 `json:"id"`
					TurnID          domain.TurnID          `json:"turnId,omitempty"`
					Title           string                 `json:"title"`
					Kind            domain.AgentPageKind   `json:"kind"`
					WaitForResponse bool                   `json:"waitForResponse"`
					Status          domain.AgentPageStatus `json:"status"`
					Response        json.RawMessage        `json:"response,omitempty"`
					CreatedAt       time.Time              `json:"createdAt"`
					AnsweredAt      *time.Time             `json:"answeredAt,omitempty"`
				}
				meta := make([]exportPageMeta, 0, len(apList))
				for _, p := range apList {
					meta = append(meta, exportPageMeta{
						ID: p.ID, TurnID: p.TurnID, Title: p.Title, Kind: p.Kind,
						WaitForResponse: p.WaitForResponse, Status: p.Status,
						Response: p.Response, CreatedAt: p.CreatedAt, AnsweredAt: p.AnsweredAt,
					})
				}
				if err := writeZIPEntry(zw, prefix+"pages.json", now, func(ew io.Writer) error {
					return json.NewEncoder(ew).Encode(meta)
				}); err != nil {
					_ = zw.Close()
					return err
				}
			}
		}

		if e.files != nil {
			items := app.ForkItems(events)
			for _, it := range items {
				if it.Kind != domain.ItemUserMessage {
					continue
				}
				for _, imgID := range it.Images {
					if err := e.writeAttachment(ctx, zw, snap.ID, "images", imgID, now, seenAttach, &totalAttachBytes, &missing); err != nil {
						_ = zw.Close()
						return err
					}
				}
			}
			for _, offID := range app.OfficeIDsInUserItems(items) {
				if err := e.writeAttachment(ctx, zw, snap.ID, "office", offID, now, seenAttach, &totalAttachBytes, &missing); err != nil {
					_ = zw.Close()
					return err
				}
			}
		}
	}

	if len(missing) > 0 {
		if err := writeZIPEntry(zw, "attachments-missing.txt", now, func(ew io.Writer) error {
			_, werr := io.WriteString(ew, strings.Join(missing, "\n")+"\n")
			return werr
		}); err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}

func (e *SessionExport) writeAttachment(
	ctx context.Context,
	zw *zip.Writer,
	sid domain.SessionID,
	kind, id string,
	now time.Time,
	seen map[string]bool,
	totalBytes *int64,
	missing *[]string,
) error {
	safeSID := sanitizeZIPSegment(string(sid))
	safeID := sanitizeZIPSegment(id)
	if safeSID == "" || safeID == "" {
		return fmt.Errorf("invalid attachment identifier %q/%q", sid, id)
	}
	zipPath := path.Join("attachments", kind, safeSID, safeID)
	if seen[zipPath] {
		return nil
	}
	seen[zipPath] = true

	rc, size, err := e.files.ReadAttachment(ctx, sid, kind, id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			*missing = append(*missing, fmt.Sprintf("%s: missing", zipPath))
			return nil
		}
		return err
	}
	defer func() { _ = rc.Close() }()

	if size > 0 && *totalBytes+size > exportMaxAttachmentByte {
		*missing = append(*missing, fmt.Sprintf("%s: skipped (archive attachment limit exceeded)", zipPath))
		return nil
	}
	var written int64
	err = writeZIPEntry(zw, zipPath, now, func(ew io.Writer) error {
		n, cerr := io.Copy(ew, io.LimitReader(rc, exportMaxAttachmentByte-*totalBytes+1))
		written = n
		return cerr
	})
	*totalBytes += written
	return err
}

func (e *SessionExport) readAllEvents(ctx context.Context, id domain.SessionID) ([]domain.Event, error) {
	cutoff := e.lastSeq.LastSeq(id)
	if cutoff == 0 {
		return nil, nil
	}
	var all []domain.Event
	var after domain.Seq
	for after < cutoff {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := e.pages.ReadEvents(ctx, id, after, exportPageSize)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, ev := range page {
			if ev.Seq > cutoff {
				return all, nil
			}
			all = append(all, ev)
			after = ev.Seq
		}
	}
	return all, nil
}

func collectSubagentTree(root domain.SessionSnapshot, all []domain.SessionSnapshot, limit int) []domain.SessionSnapshot {
	byParent := make(map[domain.SessionID][]domain.SessionSnapshot)
	for _, s := range all {
		if s.ParentID != "" {
			byParent[s.ParentID] = append(byParent[s.ParentID], s)
		}
	}
	out := []domain.SessionSnapshot{root}
	seen := map[domain.SessionID]bool{root.ID: true}
	for i := 0; i < len(out) && len(out) < limit; i++ {
		cur := out[i]
		for _, child := range byParent[cur.ID] {
			if seen[child.ID] {
				continue
			}
			seen[child.ID] = true
			out = append(out, child)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func writeZIPEntry(zw *zip.Writer, name string, modTime time.Time, fn func(io.Writer) error) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: modTime,
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	return fn(w)
}

func sanitizeZIPSegment(s string) string {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") {
		return ""
	}
	return s
}

// SessionMarkdown renders a portable, human-readable Markdown transcript.
func SessionMarkdown(snap domain.SessionSnapshot, events []domain.Event, feedback ...domain.FeedbackEntry) string {
	var b strings.Builder
	title := strings.TrimSpace(snap.Title)
	if title == "" {
		title = "Untitled Session"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "- **ID**: `%s`\n", snap.ID)
	fmt.Fprintf(&b, "- **Agent**: `%s`\n", snap.Agent)
	if snap.Cwd != "" {
		fmt.Fprintf(&b, "- **Folder**: `%s`\n", snap.Cwd)
	}
	if !snap.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "- **Created**: %s\n", snap.CreatedAt.UTC().Format(time.RFC3339))
	}
	b.WriteString("\n")

	items := app.ForkItems(events)
	// Group items into turns by user message boundaries or TurnID.
	type turnGroup struct {
		items []domain.Item
	}
	var turns []turnGroup
	for _, it := range items {
		switch it.Kind {
		case domain.ItemReasoning, domain.ItemContext, domain.ItemHook, domain.ItemDecision:
			continue
		}
		if it.Kind == domain.ItemUserMessage || len(turns) == 0 {
			turns = append(turns, turnGroup{})
		}
		turns[len(turns)-1].items = append(turns[len(turns)-1].items, it)
	}

	for _, tg := range turns {
		lastAssistantIdx := -1
		for i, it := range tg.items {
			if it.Kind == domain.ItemAssistantMessage && strings.TrimSpace(it.Text) != "" {
				lastAssistantIdx = i
			}
		}
		for i, it := range tg.items {
			switch it.Kind {
			case domain.ItemUserMessage:
				for _, line := range strings.Split(strings.TrimRight(it.Text, "\n"), "\n") {
					b.WriteString("> ")
					b.WriteString(line)
					b.WriteString("\n")
				}
				if len(it.Images) > 0 {
					fmt.Fprintf(&b, "> _Attachments: %s_\n", strings.Join(it.Images, ", "))
				}
				b.WriteString("\n")
			case domain.ItemAssistantMessage:
				body := closeOpenFences(strings.TrimRight(it.Text, "\n"))
				if body == "" {
					continue
				}
				if i == lastAssistantIdx {
					b.WriteString(body)
					b.WriteString("\n\n")
				} else {
					b.WriteString("<details>\n<summary>Intermediate message</summary>\n\n")
					b.WriteString(body)
					b.WriteString("\n\n</details>\n\n")
				}
			case domain.ItemToolCall, domain.ItemCommand, domain.ItemFileChange:
				label := it.Name
				if label == "" && it.Path != "" {
					label = it.Path
				}
				if label == "" {
					label = string(it.Kind)
				}
				fmt.Fprintf(&b, "<details>\n<summary>%s</summary>\n\n", label)
				if len(it.Input) > 0 {
					fmt.Fprintf(&b, "```json\n%s\n```\n\n", string(it.Input))
				}
				if it.ExitCode != nil {
					fmt.Fprintf(&b, "Exit code: `%d`\n\n", *it.ExitCode)
				}
				if out := closeOpenFences(strings.TrimRight(it.Text, "\n")); out != "" {
					fmt.Fprintf(&b, "```\n%s\n```\n\n", out)
				}
				if diff := closeOpenFences(strings.TrimRight(it.Diff, "\n")); diff != "" {
					fmt.Fprintf(&b, "```diff\n%s\n```\n\n", diff)
				}
				b.WriteString("</details>\n\n")
			case domain.ItemError:
				body := closeOpenFences(strings.TrimRight(it.Text, "\n"))
				if body == "" {
					body = it.Name
				}
				if body != "" {
					fmt.Fprintf(&b, "> **Error**: %s\n\n", strings.ReplaceAll(body, "\n", "\n> "))
				}
			case domain.ItemPlan:
				if body := closeOpenFences(strings.TrimRight(it.Text, "\n")); body != "" {
					b.WriteString("<details>\n<summary>Plan</summary>\n\n")
					b.WriteString(body)
					b.WriteString("\n\n</details>\n\n")
				}
			}
		}
	}

	if len(feedback) > 0 {
		b.WriteString("## Feedback\n\n")
		for _, f := range feedback {
			target := string(f.Target)
			if f.ItemID != "" {
				target += " `" + string(f.ItemID) + "`"
			}
			rating := string(f.Rating)
			if rating == "" {
				rating = "note"
			}
			fmt.Fprintf(&b, "- **%s** (%s)", target, rating)
			if f.Note != "" {
				fmt.Fprintf(&b, ": %s", f.Note)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	out := strings.TrimRight(b.String(), "\n")
	return out + "\n"
}

func closeOpenFences(text string) string {
	fences := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fences++
		}
	}
	if fences%2 == 1 {
		return text + "\n```"
	}
	return text
}
