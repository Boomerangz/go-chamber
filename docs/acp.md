# ACP Server (`go-chamber acp`)

`go-chamber acp` exposes an Agent Client Protocol (ACP v1) NDJSON JSON-RPC 2.0 server over `stdin`/`stdout`. All diagnostics and logs go to `stderr`; `stdout` carries only JSON-RPC frames.

## Usage

```bash
go-chamber acp [flags]
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `-agent` | `native` | Default agent for `session/new` (`native`, `claude`, `codex`, `opencode`, `antigravity`). |
| `-model` | `""` | Default model for `session/new`. |
| `-effort` | `""` | Default reasoning effort for `session/new`. |
| `-permission-mode` | `""` | Default permission mode for `session/new`. |
| `-data` | `~/.go-chamber` | Data directory (plus standard runtime flags: `-no-claude`, `-no-opencode`, `-no-antigravity`, `-native-codex-auth`, `-native-mcp`, `-idle-timeout`, `-codex-idle-timeout`). |

## Supported Methods

- `initialize`: Returns `protocolVersion: 1`, `agentInfo`, `agentCapabilities` (`loadSession: true`, `promptCapabilities` text-only), and `authMethods: []`.
- `authenticate`: No-op success (`{}`).
- `session/new`: Creates a session in `cwd` (must be an absolute existing directory). Rejects non-empty `mcpServers` with `-32602`.
- `session/load`: Verifies `cwd` matches the stored session, replays `session/update` history, and returns `{}`.
- `session/prompt`: Accepts text content blocks, streams `session/update` notifications (`agent_message_chunk`, `agent_thought_chunk`, `tool_call`, `tool_call_update`, `plan`), forwards `RequestPermission` via server-to-client `session/request_permission`, and rejects `RequestQuestion`/`RequestElicitation` with an explanation.
- `session/cancel`: Notification that interrupts the active turn and ends the prompt with `stopReason: "cancelled"`.
