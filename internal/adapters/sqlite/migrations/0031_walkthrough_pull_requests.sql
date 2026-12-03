ALTER TABLE walkthroughs RENAME TO walkthroughs_previous;

CREATE TABLE walkthroughs (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    pull_request_url TEXT NOT NULL,
    model TEXT NOT NULL,
    language TEXT NOT NULL,
    digest TEXT NOT NULL,
    body TEXT NOT NULL,
    UNIQUE(session_id, scope, pull_request_url, model, language, digest)
);

INSERT INTO walkthroughs (rowid, session_id, scope, pull_request_url, model, language, digest, body)
SELECT rowid, session_id, scope, '', model, language, digest, body FROM walkthroughs_previous;

DROP TABLE walkthroughs_previous;
