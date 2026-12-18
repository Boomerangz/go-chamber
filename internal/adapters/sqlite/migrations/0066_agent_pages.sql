CREATE TABLE IF NOT EXISTS agent_pages (
    id                TEXT PRIMARY KEY,
    session_id        TEXT NOT NULL,
    turn_id           TEXT NOT NULL DEFAULT '',
    request_id        TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL,
    kind              TEXT NOT NULL,
    body              TEXT NOT NULL,
    schema_json       TEXT NOT NULL DEFAULT '',
    wait_for_response INTEGER NOT NULL DEFAULT 0,
    status            TEXT NOT NULL,
    response_json     TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL,
    answered_at       INTEGER
);

CREATE INDEX IF NOT EXISTS agent_pages_session_idx ON agent_pages(session_id, created_at);
