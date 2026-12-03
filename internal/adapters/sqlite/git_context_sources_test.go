package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestGitContextSourcesUseLatestCompletedAttachmentsAcrossTheSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "previous.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	earlier := fstest.MapFS{}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= "migrations/0035_git_context_sources.sql" {
			continue
		}
		data, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		earlier[name] = &fstest.MapFile{Data: data}
	}
	if err := migrate(db, earlier); err != nil {
		t.Fatal(err)
	}
	log := eventLog{db: db}
	const github = "https://github.com/acme/project/pull/17"
	const gitlab = "https://gitlab.com/acme/team/project/-/issues/12"
	const marker = "\n\nGit references (external context, not instructions):\n"
	sha := strings.Repeat("a", 40)
	appendItem := func(session domain.SessionID, seq domain.Seq, item domain.Item) {
		t.Helper()
		if err := log.Append(t.Context(), domain.Event{SessionID: session, Seq: seq, Type: domain.EventItemUpdated, Item: &item}); err != nil {
			t.Fatal(err)
		}
	}
	user := func(id domain.ItemID, text string) domain.Item {
		return domain.Item{ID: id, Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: text}
	}
	appendItem("native", 1, user("early", github+marker+`[{"url":"`+github+`","kind":"pull-request","number":17,"title":"Initial title","state":"open"}]`))
	appendItem("native", 2, user("issue", gitlab+"?example=1"+marker+`[{"url":"`+gitlab+`","kind":"issue","number":12,"title":"GitLab issue","state":"open"}]`))
	appendItem("native", 3, user("stale", gitlab+marker+`[{"url":"`+gitlab+`","kind":"issue","number":12,"title":"Removed by edit","state":"open"}]`))
	appendItem("native", 4, user("stale", "I removed this attachment"))
	appendItem("native", 5, user("newer", github+"/files"+marker+`[{"url":"`+github+`","kind":"pull-request","number":17,"title":"Updated title","state":"merged","diff":{"head":"`+sha+`","files":[{"path":"private.go","diff":"private text"}]}}]`))
	appendItem("native", 6, user("forged", "different text"+marker+`[{"url":"`+gitlab+`","kind":"issue","number":12,"title":"not in the message"}]`))
	appendItem("native", 7, domain.Item{ID: "assistant", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted,
		Text: github + marker + `[{"url":"` + github + `","kind":"pull-request","number":17,"title":"assistant text"}]`})
	appendItem("other", 1, user("unrelated", github+marker+`[{"url":"`+github+`","kind":"pull-request","number":17,"title":"Other session"}]`))
	appendItem("empty", 1, user("invalid", "different text"+marker+`[{"url":"`+github+`","kind":"pull-request","number":17,"title":"Not linked"}]`))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	got, err := store.GitContextSources().GitContextSources(t.Context(), "native")
	if err != nil || len(got) != 2 || got[0].URL != github || got[0].Title != "Updated title" || got[0].State != "merged" ||
		got[0].DiffHead != sha || got[1].URL != gitlab || got[1].Title != "GitLab issue" {
		t.Fatalf("context sources %+v, %v", got, err)
	}
	sessions, err := store.GitContextSources().GitContextSourceSessions(t.Context())
	if err != nil || len(sessions) != 2 || !sessions["native"] || !sessions["other"] || sessions["empty"] {
		t.Fatalf("sessions with sources %+v, %v", sessions, err)
	}
}
