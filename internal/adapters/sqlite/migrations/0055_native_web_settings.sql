CREATE TABLE native_web_settings (
	singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
	enabled INTEGER NOT NULL DEFAULT 0,
	fetch_enabled INTEGER NOT NULL DEFAULT 0,
	provider TEXT NOT NULL DEFAULT 'brave' CHECK (provider IN ('brave', 'tavily', 'searxng')),
	endpoint TEXT NOT NULL DEFAULT '',
	credential_env TEXT NOT NULL DEFAULT '',
	timeout_seconds INTEGER NOT NULL DEFAULT 15 CHECK (timeout_seconds BETWEEN 5 AND 30),
	fetch_timeout_seconds INTEGER NOT NULL DEFAULT 20 CHECK (fetch_timeout_seconds BETWEEN 5 AND 60),
	max_results INTEGER NOT NULL DEFAULT 5 CHECK (max_results BETWEEN 1 AND 10)
);
