package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type projectKnowledgeRepo struct{ db, read *sql.DB }

func (s *Store) ProjectKnowledge() knowledge.ProjectKnowledgeRepo {
	return projectKnowledgeRepo{s.db, s.read}
}

const projectEntryView = `SELECT e.id, e.kind, e.title, e.body, e.done, e.from_agent, e.revision, e.updated_at,
	COALESCE(e.plan_id, ''), COALESCE(e.session_id, ''),
	COALESCE(e.source_session_id, ''), COALESCE(e.source_item_id, ''),
	(SELECT json_group_array(dep.depends_on) FROM project_knowledge_dependencies AS dep WHERE dep.todo_id=e.id),
	NOT e.done AND EXISTS (
		SELECT 1 FROM project_knowledge_dependencies AS dep
		JOIN project_knowledge AS prerequisite ON prerequisite.id=dep.depends_on
		WHERE dep.todo_id=e.id AND NOT prerequisite.done
	) FROM project_knowledge AS e`

func scanProjectEntry(row scanner) (domain.ProjectEntry, error) {
	var entry domain.ProjectEntry
	var updated, dependencies string
	var source domain.MessageSource
	if err := row.Scan(&entry.ID, &entry.Kind, &entry.Title, &entry.Body, &entry.Done, &entry.FromAgent, &entry.Revision, &updated,
		&entry.PlanID, &entry.SessionID, &source.SessionID, &source.ItemID, &dependencies, &entry.Blocked); err != nil {
		return entry, err
	}
	if source.SessionID != "" {
		entry.Source = &source
	}
	var err error
	entry.UpdatedAt, err = parseTime(updated)
	return entry, errors.Join(err, json.Unmarshal([]byte(dependencies), &entry.DependsOn))
}

func (r projectKnowledgeRepo) ListProjectEntries(ctx context.Context, project string) ([]domain.ProjectEntry, error) {
	return r.listEntries(ctx, projectEntryView+` WHERE e.project=? ORDER BY e.updated_at DESC, e.id`, project)
}

func (r projectKnowledgeRepo) ListProjectPins(ctx context.Context, project string, id domain.SessionID) ([]domain.ProjectEntry, error) {
	return r.listEntries(ctx, projectEntryView+`
		JOIN project_knowledge_pins AS pin ON pin.entry_id=e.id
		WHERE pin.session_id=? AND e.project=? ORDER BY pin.rowid`, id, project)
}

func (r projectKnowledgeRepo) listEntries(ctx context.Context, query string, params ...any) ([]domain.ProjectEntry, error) {
	rows, err := r.read.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []domain.ProjectEntry{}
	for rows.Next() {
		entry, err := scanProjectEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (r projectKnowledgeRepo) SetProjectPin(ctx context.Context, project string, id domain.SessionID, entry string, pinned bool) error {
	if pinned {
		_, err := r.db.ExecContext(ctx, `INSERT INTO project_knowledge_pins (session_id, entry_id)
			SELECT ?, id FROM project_knowledge WHERE project=? AND id=? AND kind IN ('note','plan')
			ON CONFLICT(session_id, entry_id) DO NOTHING`, id, project, entry)
		return err
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM project_knowledge_pins
		WHERE session_id=? AND entry_id IN (SELECT id FROM project_knowledge WHERE project=? AND id=?)`, id, project, entry)
	return err
}

func (r projectKnowledgeRepo) GetProjectEntry(ctx context.Context, project, id string) (domain.ProjectEntry, error) {
	return getProjectEntry(ctx, r.read, project, id)
}

func getProjectEntry(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, project, id string) (domain.ProjectEntry, error) {
	entry, err := scanProjectEntry(db.QueryRowContext(ctx, projectEntryView+` WHERE e.project=? AND e.id=?`, project, id))
	if errors.Is(err, sql.ErrNoRows) {
		return entry, knowledge.ErrProjectEntryMissing
	}
	return entry, err
}

func (r projectKnowledgeRepo) SaveProjectEntry(ctx context.Context, project string, entry domain.ProjectEntry) (domain.ProjectEntry, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	var previous domain.ProjectEntry
	if entry.Revision != 0 {
		previous, err = getProjectEntry(ctx, tx, project, entry.ID)
		if err != nil {
			return domain.ProjectEntry{}, err
		}
		if previous.Revision != entry.Revision || previous.Kind != entry.Kind {
			return domain.ProjectEntry{}, knowledge.ErrProjectEntryChanged
		}
	}
	if err := validateProjectLinks(ctx, tx, project, entry); err != nil {
		return domain.ProjectEntry{}, err
	}
	updated := formatTime(entry.UpdatedAt)
	if entry.Revision == 0 {
		var source domain.MessageSource
		if entry.Source != nil {
			source = *entry.Source
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=?)`, source.SessionID).Scan(&exists); err != nil {
				return domain.ProjectEntry{}, err
			}
			if !exists {
				return domain.ProjectEntry{}, knowledge.ErrProjectNoteMessage
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO project_knowledge
			(project, id, kind, title, body, done, from_agent, revision, updated_at, plan_id, source_session_id, source_item_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''))`,
			project, entry.ID, entry.Kind, entry.Title, entry.Body, entry.Done, entry.FromAgent, updated, entry.PlanID, source.SessionID, source.ItemID)
	} else {
		if previous.Kind == domain.ProjectTodo && previous.PlanID != entry.PlanID {
			if err := detachPrerequisite(ctx, tx, entry.ID, updated); err != nil {
				return domain.ProjectEntry{}, err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE project_knowledge SET title=?, body=?, done=?, revision=revision+1, updated_at=?, plan_id=NULLIF(?, '')
			WHERE project=? AND id=?`, entry.Title, entry.Body, entry.Done, updated, entry.PlanID, project, entry.ID)
	}
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	if err := saveProjectDependencies(ctx, tx, entry.ID, previous.DependsOn, entry.DependsOn); err != nil {
		return domain.ProjectEntry{}, err
	}
	saved, err := getProjectEntry(ctx, tx, project, entry.ID)
	if err != nil {
		return saved, err
	}
	return saved, tx.Commit()
}

func (r projectKnowledgeRepo) DeleteProjectEntry(ctx context.Context, project, id string, revision int64, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	entry, err := getProjectEntry(ctx, tx, project, id)
	if err != nil {
		return err
	}
	if entry.Revision != revision {
		return knowledge.ErrProjectEntryChanged
	}
	updated := formatTime(now)
	switch entry.Kind {
	case domain.ProjectPlan:
		if err := detachProjectPlan(ctx, tx, id, updated); err != nil {
			return err
		}
	case domain.ProjectTodo:
		if err := detachPrerequisite(ctx, tx, id, updated); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_knowledge WHERE project=? AND id=?`, project, id); err != nil {
		return err
	}
	return tx.Commit()
}
