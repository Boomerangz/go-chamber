CREATE TABLE scheduled_worktree_cleanup (
    run_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    worktree BLOB NOT NULL,
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX scheduled_worktree_cleanup_pending ON scheduled_worktree_cleanup(status)
    WHERE status IN ('waiting', 'removing');
