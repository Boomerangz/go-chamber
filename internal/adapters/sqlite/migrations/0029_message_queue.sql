CREATE TABLE message_queue (
    seq INTEGER PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    id TEXT NOT NULL UNIQUE,
    text TEXT NOT NULL,
    images TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'sending', 'failed')),
    error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX message_queue_session_sequence ON message_queue(session_id, seq);
