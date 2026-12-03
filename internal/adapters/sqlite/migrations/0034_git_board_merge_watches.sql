CREATE TABLE git_board_merge_watches (
    repository TEXT NOT NULL,
    number INTEGER NOT NULL,
    id TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    directory TEXT NOT NULL,
    PRIMARY KEY (repository, number)
);
