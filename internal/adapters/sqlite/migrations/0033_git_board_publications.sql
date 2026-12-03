CREATE TABLE git_board_publications (
    item_url TEXT NOT NULL,
    publication_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    receipt TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(item_url, publication_id)
);
