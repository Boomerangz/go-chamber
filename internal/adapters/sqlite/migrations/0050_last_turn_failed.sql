ALTER TABLE sessions ADD COLUMN last_turn_failed INTEGER NOT NULL DEFAULT 0;

UPDATE sessions
SET last_turn_failed = COALESCE((
  SELECT json_extract(body, '$.result.isError') = 1
    AND COALESCE(json_extract(body, '$.result.stopped'), 0) = 0
    AND COALESCE(json_extract(body, '$.result.interruptionReason'), '') = ''
  FROM events
  WHERE session_id = sessions.id AND type = 'turn.ended'
  ORDER BY seq DESC LIMIT 1
), 0);
