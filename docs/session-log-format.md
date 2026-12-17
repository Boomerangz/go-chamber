# Session Log Format (`go-chamber-session` v1)

`go-chamber` exports portable session logs as line-delimited JSON (JSONL) using format `go-chamber-session` version `1`.

## Structure

1. **Header line (line 1)**:
   ```json
   {"type":"session","format":"go-chamber-session","version":1,"exportedAt":"2026-12-18T10:00:00Z","eventCount":42,"session":{...}}
   ```
2. **Event lines**: one `domain.Event` JSON object per line in ascending `seq` order, including `text.delta` and `item.updated`.

## Versioning Rules

- `SessionLogVersion = 1`. Unknown versions `> SessionLogVersion` fail closed with `ErrUnsupportedLogVersion`.
- Older versions (`< SessionLogVersion`) are upgraded in-memory via `sessionLogHeaderMigrations` on read without mutating the source file.
- Unknown event types inside a supported version are preserved when decoding and ignored when folding transcripts.

## ZIP Archive Layout

`GET /api/sessions/{id}/export?format=zip&subagents=1` streams a ZIP archive containing:
- `session.jsonl`
- `transcript.md`
- `subagents/<childId>/session.jsonl` and `subagents/<childId>/transcript.md` (recursive `ParentID` tree, capped at 200 sessions; forks are excluded)
- `attachments/images/<sessionId>/<imageId>` and `attachments/office/<sessionId>/<officeId>` (capped at 256 MiB total)
- `attachments-missing.txt` (when referenced attachments are absent on disk)

## Excluded Data

- `native_conversations` (provider-internal state)
- External CLI transcripts on disk
- Workspace source files, running terminals, and background jobs
