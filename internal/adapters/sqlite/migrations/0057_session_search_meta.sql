ALTER TABLE message_keys ADD COLUMN kind TEXT NOT NULL DEFAULT '';
ALTER TABLE message_keys ADD COLUMN seq INTEGER NOT NULL DEFAULT 0;

UPDATE message_keys SET
  kind = COALESCE((SELECT json_extract(e.body, '$.item.kind') FROM events e
    INDEXED BY events_updates WHERE e.session_id = message_keys.session_id
    AND e.item_id = message_keys.item_id AND e.type = 'item.updated'
    ORDER BY e.seq DESC LIMIT 1), ''),
  seq = COALESCE((SELECT MAX(e.seq) FROM events e
    INDEXED BY events_updates WHERE e.session_id = message_keys.session_id
    AND e.item_id = message_keys.item_id AND e.type = 'item.updated'), 0);
