ALTER TABLE project_knowledge ADD COLUMN source_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL;
ALTER TABLE project_knowledge ADD COLUMN source_item_id TEXT CHECK (
    (source_item_id IS NULL AND source_session_id IS NULL) OR
    (source_item_id IS NOT NULL AND source_session_id IS NOT NULL AND kind='note')
);

CREATE INDEX project_note_source ON project_knowledge(source_session_id) WHERE source_session_id IS NOT NULL;

CREATE TRIGGER clear_deleted_project_note_source BEFORE DELETE ON sessions
BEGIN
    UPDATE project_knowledge
    SET source_session_id=NULL, source_item_id=NULL, revision=revision+1
    WHERE source_session_id=OLD.id;
END;
