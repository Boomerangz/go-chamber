CREATE TABLE native_permission_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    project TEXT NOT NULL,
    tool TEXT NOT NULL,
    resource TEXT NOT NULL,
    literal INTEGER NOT NULL,
    effect TEXT NOT NULL CHECK (effect IN ('allow', 'ask', 'deny'))
);

CREATE INDEX native_permission_rules_scope ON native_permission_rules(project, id);
