package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitBoardMergeWatchPersistsAndRejectsAnOldClaim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "merge-watches.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first := githost.GitBoardMergeWatch{ID: "first", Repository: "acme/service", Number: 17, Title: "Example", Directory: "/repo"}
	if err := db.GitBoardMergeWatches().Save(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := db.GitBoardMergeWatches()
	if watches, err := repo.List(t.Context()); err != nil || len(watches) != 1 || watches[0] != first {
		t.Fatalf("restored %+v, %v", watches, err)
	}
	replacement := first
	replacement.ID = "second"
	if err := repo.Save(t.Context(), replacement); err != nil {
		t.Fatal(err)
	}
	if claimed, err := repo.Take(t.Context(), first); err != nil || claimed {
		t.Fatalf("stale claim %t, %v", claimed, err)
	}
	if claimed, err := repo.Take(t.Context(), replacement); err != nil || !claimed {
		t.Fatalf("current claim %t, %v", claimed, err)
	}
	if claimed, err := repo.Take(t.Context(), replacement); err != nil || claimed {
		t.Fatalf("already claimed %t, %v", claimed, err)
	}
}
