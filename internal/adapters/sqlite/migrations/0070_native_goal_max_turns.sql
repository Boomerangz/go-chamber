CREATE TABLE IF NOT EXISTS native_goal_settings (
    singleton      INTEGER PRIMARY KEY CHECK (singleton = 1),
    max_auto_turns INTEGER NOT NULL DEFAULT 20 CHECK (max_auto_turns BETWEEN 1 AND 200)
);
