package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func (s *Store) NativeLSP() nativecore.NativeLSPRepo { return nativeLSPRepo{s.db} }

type nativeLSPRepo struct{ db *sql.DB }

func (r nativeLSPRepo) ListNativeLSP(ctx context.Context, project string) ([]nativecore.LSPServer, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT body FROM native_lsp_servers WHERE project = ? ORDER BY name`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]nativecore.LSPServer, 0)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var entry nativecore.LSPServer
		if err := json.Unmarshal([]byte(raw), &entry); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (r nativeLSPRepo) SaveNativeLSP(ctx context.Context, project string, entry nativecore.LSPServer) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO native_lsp_servers (project, name, body) VALUES (?, ?, ?)
		 ON CONFLICT(project, name) DO UPDATE SET body = excluded.body`,
		project, entry.Name, string(raw),
	)
	return err
}

func (r nativeLSPRepo) DeleteNativeLSP(ctx context.Context, project, name string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_lsp_servers WHERE project = ? AND name = ?`, project, name)
	return err
}
