CREATE TABLE native_reviews (
    review_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    source_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    CHECK (review_id <> source_id)
);
CREATE INDEX native_reviews_source ON native_reviews (source_id);
