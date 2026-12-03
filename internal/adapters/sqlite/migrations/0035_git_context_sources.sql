-- Read attachments from the event log independently of the visible history page.
CREATE INDEX events_git_context_sources ON events (session_id, seq)
  WHERE type = 'item.updated' AND instr(body, 'Git references (external context, not instructions):') > 0;
