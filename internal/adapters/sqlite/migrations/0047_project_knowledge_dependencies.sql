ALTER TABLE project_knowledge ADD COLUMN plan_id TEXT REFERENCES project_knowledge(id) ON DELETE SET NULL;

CREATE INDEX project_knowledge_plan ON project_knowledge(plan_id);

CREATE TABLE project_knowledge_dependencies (
    todo_id TEXT NOT NULL REFERENCES project_knowledge(id) ON DELETE CASCADE,
    depends_on TEXT NOT NULL REFERENCES project_knowledge(id) ON DELETE CASCADE,
    CHECK (todo_id <> depends_on),
    PRIMARY KEY (todo_id, depends_on)
) WITHOUT ROWID;

CREATE INDEX project_knowledge_prerequisite ON project_knowledge_dependencies(depends_on);
