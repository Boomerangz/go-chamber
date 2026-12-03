ALTER TABLE walkthroughs RENAME TO walkthroughs_previous;

CREATE TABLE walkthroughs (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    model TEXT NOT NULL,
    digest TEXT NOT NULL,
    body TEXT NOT NULL,
    UNIQUE(session_id, scope, model, digest)
);

INSERT INTO walkthroughs (rowid, session_id, scope, model, digest, body)
SELECT rowid, session_id, '', model, digest, body FROM walkthroughs_previous;

DROP TABLE walkthroughs_previous;
