CREATE TABLE scheduled_tasks (
    id TEXT PRIMARY KEY,
    revision INTEGER NOT NULL,
    next_at TEXT NOT NULL,
    body TEXT NOT NULL
);

CREATE TABLE scheduled_runs (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES scheduled_tasks(id) ON DELETE CASCADE,
    scheduled_for TEXT NOT NULL,
    started_at TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX scheduled_runs_by_task ON scheduled_runs(task_id, started_at DESC);
