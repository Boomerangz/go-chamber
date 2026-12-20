CREATE TABLE IF NOT EXISTS rtc_signaling_settings (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    signaling_url TEXT NOT NULL DEFAULT '',
    signaling_secret TEXT NOT NULL DEFAULT ''
);
