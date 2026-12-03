package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func validateProjectLinks(ctx context.Context, tx *sql.Tx, project string, entry domain.ProjectEntry) error {
	if entry.PlanID == "" {
		return nil
	}
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_knowledge WHERE id=? AND project=? AND kind='plan')`,
		entry.PlanID, project).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf("%w: choose a plan in this project", domain.ErrInvalidProjectEntry)
	}
	if len(entry.DependsOn) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id, dep.depends_on FROM project_knowledge AS e
		LEFT JOIN project_knowledge_dependencies AS dep ON dep.todo_id=e.id
		WHERE e.project=? AND e.plan_id=? AND e.kind='todo'`, project, entry.PlanID)
	if err != nil {
		return err
	}
	defer rows.Close()
	graph := map[string][]string{}
	for rows.Next() {
		var id string
		var prerequisite sql.NullString
		if err := rows.Scan(&id, &prerequisite); err != nil {
			return err
		}
		if _, found := graph[id]; !found {
			graph[id] = nil
		}
		if prerequisite.Valid {
			graph[id] = append(graph[id], prerequisite.String)
		}
	}
	return errors.Join(rows.Err(), entry.ValidateDependencies(graph))
}

func saveProjectDependencies(ctx context.Context, tx *sql.Tx, id string, before, after []string) error {
	sorted := slices.Clone(after)
	slices.Sort(sorted)
	if slices.Equal(before, sorted) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_knowledge_dependencies WHERE todo_id=?`, id); err != nil {
		return err
	}
	for _, prerequisite := range sorted {
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_knowledge_dependencies (todo_id, depends_on) VALUES (?, ?)`, id, prerequisite); err != nil {
			return err
		}
	}
	return nil
}

func detachPrerequisite(ctx context.Context, tx *sql.Tx, id, updated string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE project_knowledge SET revision=revision+1, updated_at=?
		WHERE id IN (SELECT todo_id FROM project_knowledge_dependencies WHERE depends_on=?)`, updated, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM project_knowledge_dependencies WHERE depends_on=?`, id)
	return err
}

func detachProjectPlan(ctx context.Context, tx *sql.Tx, id, updated string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_knowledge_dependencies
		WHERE todo_id IN (SELECT id FROM project_knowledge WHERE plan_id=?)`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE project_knowledge SET revision=revision+1, updated_at=? WHERE plan_id=?`, updated, id)
	return err
}
