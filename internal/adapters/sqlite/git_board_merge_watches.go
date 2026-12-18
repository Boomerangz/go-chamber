package sqlite

import (
	"context"
	"database/sql"

	"github.com/igorzygin/go-chamber/internal/app/githost"
)

type gitBoardMergeWatchRepo struct{ db, read *sql.DB }

func (s *Store) GitBoardMergeWatches() githost.GitBoardMergeWatchRepo {
	return gitBoardMergeWatchRepo{s.db, s.read}
}

func (r gitBoardMergeWatchRepo) Save(ctx context.Context, watch githost.GitBoardMergeWatch) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO git_board_merge_watches(repository, number, id, title, directory) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(repository, number) DO UPDATE SET id = excluded.id, title = excluded.title, directory = excluded.directory`,
		watch.Repository, watch.Number, watch.ID, watch.Title, watch.Directory)
	return err
}

func (r gitBoardMergeWatchRepo) List(ctx context.Context) ([]githost.GitBoardMergeWatch, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT repository, number, id, title, directory FROM git_board_merge_watches`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var watches []githost.GitBoardMergeWatch
	for rows.Next() {
		var watch githost.GitBoardMergeWatch
		if err := rows.Scan(&watch.Repository, &watch.Number, &watch.ID, &watch.Title, &watch.Directory); err != nil {
			return nil, err
		}
		watches = append(watches, watch)
	}
	return watches, rows.Err()
}

func (r gitBoardMergeWatchRepo) Stop(ctx context.Context, repo string, number int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM git_board_merge_watches WHERE repository = ? AND number = ?`, repo, number)
	return err
}

func (r gitBoardMergeWatchRepo) Take(ctx context.Context, watch githost.GitBoardMergeWatch) (bool, error) {
	result, err := r.db.ExecContext(ctx, `DELETE FROM git_board_merge_watches WHERE id = ?`, watch.ID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
