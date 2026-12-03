CREATE TABLE project_knowledge_pins (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    entry_id TEXT NOT NULL REFERENCES project_knowledge(id) ON DELETE CASCADE,
    PRIMARY KEY (session_id, entry_id)
);

CREATE INDEX project_knowledge_pins_entry ON project_knowledge_pins(entry_id);
