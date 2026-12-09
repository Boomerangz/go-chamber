CREATE TABLE native_runtime_settings (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    turn_step_limit INTEGER NOT NULL CHECK (turn_step_limit > 0)
);
