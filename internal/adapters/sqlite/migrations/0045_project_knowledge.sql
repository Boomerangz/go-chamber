CREATE TABLE project_knowledge (
    id TEXT PRIMARY KEY,
    project TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('note', 'todo', 'plan')),
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    done INTEGER NOT NULL,
    from_agent INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX project_knowledge_project ON project_knowledge(project, updated_at DESC, id);
