package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativePermissionRuleRepo struct{ db *sql.DB }

func (s *Store) NativePermissionRules() nativecore.NativePermissionRuleRepo {
	return nativePermissionRuleRepo{s.db}
}

func (r nativePermissionRuleRepo) ListNativePermissionRules(ctx context.Context, project string) ([]domain.NativePermissionRule, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, CASE WHEN project='' THEN 'personal' ELSE 'project' END, tool, resource, literal, effect
		FROM native_permission_rules WHERE project IN ('', ?) ORDER BY project, id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []domain.NativePermissionRule{}
	for rows.Next() {
		var rule domain.NativePermissionRule
		if err := rows.Scan(&rule.ID, &rule.Scope, &rule.Tool, &rule.Resource, &rule.Literal, &rule.Effect); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (r nativePermissionRuleRepo) SaveNativePermissionRule(ctx context.Context, project string, rule domain.NativePermissionRule) error {
	if rule.ID == 0 {
		_, err := r.db.ExecContext(ctx, `INSERT INTO native_permission_rules(project, tool, resource, literal, effect) VALUES (?, ?, ?, ?, ?)`,
			project, rule.Tool, rule.Resource, rule.Literal, rule.Effect)
		return err
	}
	return nativeRuleChanged(r.db.ExecContext(ctx, `UPDATE native_permission_rules SET tool=?, resource=?, literal=?, effect=? WHERE project=? AND id=?`,
		rule.Tool, rule.Resource, rule.Literal, rule.Effect, project, rule.ID))
}

func (r nativePermissionRuleRepo) DeleteNativePermissionRule(ctx context.Context, project string, id int64) error {
	return nativeRuleChanged(r.db.ExecContext(ctx, `DELETE FROM native_permission_rules WHERE project=? AND id=?`, project, id))
}

func (r nativePermissionRuleRepo) AppliedNativePermissionFile(ctx context.Context, project string) (*nativecore.NativePermissionFile, error) {
	var encoded []byte
	err := r.db.QueryRowContext(ctx, `SELECT document FROM native_permission_files WHERE project=?`, project).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file nativecore.NativePermissionFile
	if err := json.Unmarshal(encoded, &file); err != nil {
		return nil, err
	}
	return &file, nil
}

func (r nativePermissionRuleRepo) SaveNativePermissionFile(ctx context.Context, project string, file *nativecore.NativePermissionFile) error {
	if file == nil {
		_, err := r.db.ExecContext(ctx, `DELETE FROM native_permission_files WHERE project=?`, project)
		return err
	}
	encoded, err := json.Marshal(file)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO native_permission_files(project, document) VALUES (?, ?)
		ON CONFLICT(project) DO UPDATE SET document=excluded.document`, project, encoded)
	return err
}

func nativeRuleChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return nativecore.ErrNativePermissionRuleMissing
	}
	return err
}
