ALTER TABLE native_reviews ADD COLUMN pull_request_snapshot TEXT NOT NULL DEFAULT '';

CREATE TABLE pull_request_publications (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    publication_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    receipt TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(session_id, publication_id)
);
