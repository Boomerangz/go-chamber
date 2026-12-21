CREATE TABLE IF NOT EXISTS native_compaction_settings (
    project TEXT PRIMARY KEY,
    body    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS native_hooks (
    project TEXT NOT NULL,
    id      TEXT NOT NULL,
    body    TEXT NOT NULL,
    PRIMARY KEY (project, id)
);

CREATE TABLE IF NOT EXISTS native_skill_project_prefs (
    project TEXT NOT NULL,
    name    TEXT NOT NULL,
    enabled INTEGER NOT NULL,
    PRIMARY KEY (project, name)
);

CREATE TABLE IF NOT EXISTS native_session_overrides (
    session_id TEXT PRIMARY KEY,
    body       TEXT NOT NULL
);
