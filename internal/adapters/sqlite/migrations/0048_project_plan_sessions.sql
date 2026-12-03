ALTER TABLE project_knowledge ADD COLUMN session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL;

CREATE INDEX project_plan_session ON project_knowledge(session_id) WHERE session_id IS NOT NULL;

CREATE TRIGGER clear_deleted_project_plan_session BEFORE DELETE ON sessions
BEGIN
    UPDATE project_knowledge
    SET session_id=NULL, revision=revision+1
    WHERE session_id=OLD.id;
END;
