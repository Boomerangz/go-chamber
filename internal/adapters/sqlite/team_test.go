package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestTeamRepoCRUDCASAndEraseSession(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "chamber.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Save a root session so EraseSession cleans up its board.
	root, _ := domain.NewSession("root-1", domain.AgentNative, "/w")
	if err := store.Sessions().Save(ctx, root.Snapshot()); err != nil {
		t.Fatal(err)
	}

	repo := store.TeamBoards()
	now := time.Now().UTC()

	t1, err := repo.CreateTask(ctx, "root-1", func(id domain.TeamTaskID, existing []domain.TeamTask) (domain.TeamTask, error) {
		if id != "task-1" || len(existing) != 0 {
			t.Fatalf("unexpected first id=%s existing=%d", id, len(existing))
		}
		return domain.TeamTask{ID: id, Revision: 1, Subject: "First", Status: domain.TeamTaskPending, UpdatedAt: now}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Error in build rolls back next_id
	_, err = repo.CreateTask(ctx, "root-1", func(id domain.TeamTaskID, _ []domain.TeamTask) (domain.TeamTask, error) {
		if id != "task-2" {
			t.Fatalf("want task-2, got %s", id)
		}
		return domain.TeamTask{}, errors.New("abort")
	})
	if err == nil {
		t.Fatal("expected abort error")
	}

	t2, err := repo.CreateTask(ctx, "root-1", func(id domain.TeamTaskID, existing []domain.TeamTask) (domain.TeamTask, error) {
		if id != "task-2" || len(existing) != 1 {
			t.Fatalf("after rollback want task-2 existing=1, got %s %d", id, len(existing))
		}
		return domain.TeamTask{ID: id, Revision: 1, Subject: "Second", Status: domain.TeamTaskPending, UpdatedAt: now}, nil
	})
	if err != nil || t2.ID != "task-2" {
		t.Fatalf("t2 = %+v, err=%v", t2, err)
	}

	// Update with CAS
	updated, err := repo.UpdateTask(ctx, "root-1", t1.ID, 1, func(cur domain.TeamTask, _ []domain.TeamTask) (domain.TeamTask, error) {
		cur.Status = domain.TeamTaskInProgress
		cur.Revision = 2
		return cur, nil
	})
	if err != nil || updated.Revision != 2 {
		t.Fatalf("updated = %+v, err=%v", updated, err)
	}
	if _, err := repo.UpdateTask(ctx, "root-1", t1.ID, 1, func(cur domain.TeamTask, _ []domain.TeamTask) (domain.TeamTask, error) {
		return cur, nil
	}); !errors.Is(err, nativecore.ErrTeamTaskStale) {
		t.Fatalf("want ErrTeamTaskStale, got %v", err)
	}
	if _, err := repo.UpdateTask(ctx, "root-1", "task-99", 1, func(cur domain.TeamTask, _ []domain.TeamTask) (domain.TeamTask, error) {
		return cur, nil
	}); !errors.Is(err, nativecore.ErrTeamTaskNotFound) {
		t.Fatalf("want ErrTeamTaskNotFound, got %v", err)
	}

	board, err := repo.Board(ctx, "root-1")
	if err != nil || len(board) != 2 || board[0].ID != "task-1" || board[1].ID != "task-2" {
		t.Fatalf("board = %+v, err=%v", board, err)
	}

	// EraseSession removes team_boards and team_tasks for root-1
	if err := store.EraseSession(ctx, "root-1"); err != nil {
		t.Fatal(err)
	}
	after, err := repo.Board(ctx, "root-1")
	if err != nil || len(after) != 0 {
		t.Fatalf("after erase board = %+v, err=%v", after, err)
	}
}
