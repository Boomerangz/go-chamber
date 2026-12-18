package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type nativeMCPRepo struct{ db *sql.DB }

func (s *Store) NativeMCP() nativecore.NativeMCPRepo { return nativeMCPRepo{s.db} }

func (r nativeMCPRepo) ListNativeMCP(ctx context.Context, project string) ([]nativecore.NativeMCPEntry, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT body FROM native_mcp_servers WHERE project = ? ORDER BY name`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []nativecore.NativeMCPEntry
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var entry nativecore.NativeMCPEntry
		if err := json.Unmarshal(body, &entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (r nativeMCPRepo) SaveNativeMCP(ctx context.Context, project string, entry nativecore.NativeMCPEntry) error {
	body, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO native_mcp_servers (project, name, body) VALUES (?, ?, ?)
		ON CONFLICT(project, name) DO UPDATE SET body=excluded.body`, project, entry.Name, body)
	return err
}

func (r nativeMCPRepo) DeleteNativeMCP(ctx context.Context, project, name string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_mcp_servers WHERE project = ? AND name = ?`, project, name)
	return err
}
