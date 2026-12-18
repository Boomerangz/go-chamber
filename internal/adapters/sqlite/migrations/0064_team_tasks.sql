CREATE TABLE team_boards (
    root_session_id TEXT PRIMARY KEY,
    next_id INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE team_tasks (
    root_session_id TEXT NOT NULL,
    id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    body TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (root_session_id, id)
);
