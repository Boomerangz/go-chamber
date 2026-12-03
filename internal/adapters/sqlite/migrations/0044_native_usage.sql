CREATE TABLE native_usage_daily (
    day TEXT NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    input_tokens INTEGER NOT NULL,
    output_tokens INTEGER NOT NULL,
    cached_input INTEGER NOT NULL,
    reasoning INTEGER NOT NULL,
    requests INTEGER NOT NULL,
    cost_reports INTEGER NOT NULL,
    cost_usd REAL NOT NULL,
    PRIMARY KEY (day, provider, model)
) WITHOUT ROWID;
