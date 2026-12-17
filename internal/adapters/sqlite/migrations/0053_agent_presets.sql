CREATE TABLE agent_presets (
    project TEXT NOT NULL,
    id TEXT NOT NULL,
    body TEXT NOT NULL,
    PRIMARY KEY (project, id)
);
