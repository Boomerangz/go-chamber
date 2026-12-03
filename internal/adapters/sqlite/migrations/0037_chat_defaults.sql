CREATE TABLE chat_defaults (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    agent TEXT NOT NULL,
    model TEXT NOT NULL,
    effort TEXT NOT NULL
);
