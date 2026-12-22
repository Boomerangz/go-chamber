package sqlite

import (
	"context"
	"database/sql"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type cliEnvRepo struct{ db, read *sql.DB }

func (s *Store) CLIEnv() app.CLIEnvRepo {
	return cliEnvRepo{s.db, s.read}
}

func (r cliEnvRepo) LoadAllCLIEnv(ctx context.Context) (map[domain.AgentKind][]app.CLIEnvStored, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT agent, name, value, secret FROM cli_agent_env ORDER BY agent, position, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[domain.AgentKind][]app.CLIEnvStored{}
	for rows.Next() {
		var agent string
		var entry app.CLIEnvStored
		var secret int
		if err := rows.Scan(&agent, &entry.Name, &entry.Value, &secret); err != nil {
			return nil, err
		}
		entry.Secret = secret != 0
		k := domain.AgentKind(agent)
		out[k] = append(out[k], entry)
	}
	return out, rows.Err()
}

func (r cliEnvRepo) LoadCLIEnv(ctx context.Context, agent domain.AgentKind) ([]app.CLIEnvStored, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT name, value, secret FROM cli_agent_env WHERE agent = ? ORDER BY position, name`, string(agent))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []app.CLIEnvStored
	for rows.Next() {
		var entry app.CLIEnvStored
		var secret int
		if err := rows.Scan(&entry.Name, &entry.Value, &secret); err != nil {
			return nil, err
		}
		entry.Secret = secret != 0
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (r cliEnvRepo) SaveCLIEnv(ctx context.Context, agent domain.AgentKind, entries []app.CLIEnvStored) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM cli_agent_env WHERE agent = ?`, string(agent)); err != nil {
		return err
	}
	if len(entries) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO cli_agent_env (agent, position, name, value, secret) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i, entry := range entries {
			secret := 0
			if entry.Secret {
				secret = 1
			}
			if _, err := stmt.ExecContext(ctx, string(agent), i, entry.Name, entry.Value, secret); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
