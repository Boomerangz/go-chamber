CREATE TABLE IF NOT EXISTS native_mcp_oauth_tokens (
    server_key     TEXT PRIMARY KEY,
    server_url     TEXT NOT NULL,
    client_id      TEXT NOT NULL,
    token_endpoint TEXT NOT NULL,
    access_token   TEXT NOT NULL,
    refresh_token  TEXT NOT NULL DEFAULT '',
    token_type     TEXT NOT NULL DEFAULT 'Bearer',
    scope          TEXT NOT NULL DEFAULT '',
    expires_at     INTEGER NOT NULL DEFAULT 0,
    updated_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS native_skill_prefs (
    name     TEXT PRIMARY KEY,
    disabled INTEGER NOT NULL DEFAULT 0
);
