CREATE TABLE IF NOT EXISTS rtc_settings (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    ice_servers TEXT NOT NULL,
    network_interface TEXT NOT NULL
);
