CREATE TABLE IF NOT EXISTS cli_agent_env (
    agent    TEXT NOT NULL,
    position INTEGER NOT NULL,
    name     TEXT NOT NULL,
    value    TEXT NOT NULL,
    secret   INTEGER NOT NULL DEFAULT 0 CHECK (secret IN (0, 1)),
    PRIMARY KEY (agent, name)
);

CREATE INDEX IF NOT EXISTS idx_cli_agent_env_order ON cli_agent_env(agent, position);
