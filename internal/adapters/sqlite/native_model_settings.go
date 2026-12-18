package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func (s *Store) NativeModelSettings() nativecore.NativeModelSettingsRepo {
	return nativeModelSettingsRepo{db: s.db, read: s.read}
}

type nativeModelSettingsRepo struct {
	db   *sql.DB
	read *sql.DB
}

func (r nativeModelSettingsRepo) ListProfiles(ctx context.Context) ([]nativecore.NativeModelProfile, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT id, name, model, effort, step_limit, preferred FROM native_model_profiles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []nativecore.NativeModelProfile
	for rows.Next() {
		var p nativecore.NativeModelProfile
		var pref int
		if err := rows.Scan(&p.ID, &p.Name, &p.Model, &p.Effort, &p.StepLimit, &pref); err != nil {
			return nil, err
		}
		p.Preferred = pref != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r nativeModelSettingsRepo) SaveProfile(ctx context.Context, p nativecore.NativeModelProfile) error {
	pref := 0
	if p.Preferred {
		pref = 1
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO native_model_profiles (id, name, model, effort, step_limit, preferred) VALUES (?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, model=excluded.model, effort=excluded.effort, step_limit=excluded.step_limit, preferred=excluded.preferred`,
		p.ID, p.Name, p.Model, p.Effort, p.StepLimit, pref)
	return err
}

func (r nativeModelSettingsRepo) DeleteProfile(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_model_profiles WHERE id = ?`, id)
	return err
}

func (r nativeModelSettingsRepo) GetDefault(ctx context.Context, project string) (nativecore.NativeModelDefault, error) {
	var d nativecore.NativeModelDefault
	err := r.read.QueryRowContext(ctx,
		`SELECT project, model, effort, step_limit FROM native_model_defaults WHERE project = ?`, project).
		Scan(&d.Project, &d.Model, &d.Effort, &d.StepLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return nativecore.NativeModelDefault{Project: project}, nil
	}
	return d, err
}

func (r nativeModelSettingsRepo) SetDefault(ctx context.Context, d nativecore.NativeModelDefault) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO native_model_defaults (project, model, effort, step_limit) VALUES (?,?,?,?)
		 ON CONFLICT(project) DO UPDATE SET model=excluded.model, effort=excluded.effort, step_limit=excluded.step_limit`,
		d.Project, d.Model, d.Effort, d.StepLimit)
	return err
}

func (r nativeModelSettingsRepo) DeleteDefault(ctx context.Context, project string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_model_defaults WHERE project = ?`, project)
	return err
}
