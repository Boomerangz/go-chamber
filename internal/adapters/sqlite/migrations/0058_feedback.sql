CREATE TABLE feedback (
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  target TEXT NOT NULL CHECK (target IN ('message', 'session')),
  item_id TEXT NOT NULL DEFAULT '',
  rating TEXT NOT NULL DEFAULT '' CHECK (rating IN ('', 'up', 'down')),
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (session_id, target, item_id),
  CHECK (
    (target = 'message' AND item_id <> '' AND rating IN ('up', 'down')) OR
    (target = 'session' AND item_id = '' AND rating IN ('', 'up', 'down'))
  )
) WITHOUT ROWID;
