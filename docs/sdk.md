# SDK / JSON-RPC API (`go-chamber rpc` & `POST /api/rpc`)

`go-chamber rpc` exposes a versioned JSON-RPC 2.0 NDJSON interface over `stdin`/`stdout`. The same contract (excluding `session.subscribe` and `shutdown`) is available on `POST /api/rpc` when running `go-chamber serve`.

## Lifecycle (stdio)

1. Call `initialize` with `{"protocolVersion": 1}` first. Any other method before `initialize` returns `not_initialized`.
2. Call `session.*`, `turn.wait`, and `request.*` methods.
3. Call `shutdown {}` or close `stdin` (EOF) to exit cleanly.

## Methods

- `initialize`: `{protocolVersion: 1, clientInfo?}` → `{protocolVersion, serverInfo, capabilities}`
- `session.create`: `{agent, cwd, model?, effort?, permissionMode?, approvalReviewer?}` → `{session}`
- `session.list`: `{includeArchived?, cwd?}` → `{sessions}`
- `session.get`: `{sessionId}` → `{session}`
- `session.send`: `{sessionId, text}` → `{seq}`
- `session.steer`: `{sessionId, text}` → `{seq}`
- `session.interrupt`: `{sessionId}` → `{}`
- `session.events`: `{sessionId, sinceSeq?, maxEvents?}` → `{events, nextSeq, hasMore}`
- `session.subscribe` *(stdio only)*: `{sessionId, sinceSeq?}` → `{seq}`, followed by `session.event` / `session.lagged` notifications
- `turn.wait`: `{sessionId, sinceSeq?, timeoutMs?}` → `{status, seq, final?, error?, requests?, activity?}`
- `request.list`: `{sessionId?}` → `{requests}`
- `request.respond`: `{sessionId, requestId, allow, message?, allowForSession?, answers?, content?}` → `{}`
- `shutdown` *(stdio only)*: `{}` → `{}`

## HTTP (`POST /api/rpc`)

- Requires normal bearer token authentication (rejects OAuth / web-only constraints if applicable).
- Accepts a single JSON-RPC 2.0 request object up to 1 MiB.
- Stateless: `initialize` is optional per request; `session.subscribe` and `shutdown` return `-32601` (`unsupported`).
