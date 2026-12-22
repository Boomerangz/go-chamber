# Headless CLI (`go-chamber run`)

`go-chamber run` executes a single prompt in headless mode against an existing or newly created session without starting the HTTP server.

## Usage

```bash
go-chamber run [flags] [prompt]
```

If `[prompt]` is omitted or `-`, the prompt is read from `stdin` (up to 4 MiB).

## Flags

| Flag | Default | Description |
|---|---|---|
| `--agent` | `""` | Agent kind (`claude`, `codex`, `opencode`, `antigravity`, `native`). Required when starting a new session unless resuming `--session`. |
| `--cwd` | current dir | Working directory for a new session. |
| `--session` | `""` | Existing session ID to resume. |
| `--model` | `""` | Model override. |
| `--effort` | `""` | Reasoning effort override. |
| `--permission-mode` | `""` | Permission mode override. |
| `--output` | `text` | Output format: `text`, `json`, or `stream` (NDJSON). |
| `--request-policy` | `fail` | Handling of interactive permission/question requests: `fail` or `deny`. |
| `-timeout` | `0` | Turn timeout duration (e.g. `30s`, `5m`); `0` disables timeout. |
| `-data` | `~/.go-chamber` | Data directory (also `-no-claude`, `-no-opencode`, `-no-antigravity`, `-native-codex-auth`, `-native-mcp`, `-idle-timeout`, `-codex-idle-timeout`). |

## Request Policy

Headless mode never auto-approves interactive requests:
- `fail` (default): interrupts the turn and exits with code `4` (`ExitNeedsAnswer`).
- `deny`: automatically rejects the pending request and continues the turn.

## Exit Codes

| Code | Constant | Meaning |
|---|---|---|
| `0` | `ExitOK` | Turn completed successfully. |
| `1` | `ExitError` | Runtime or turn failure. |
| `2` | `ExitInvalidArgs` | Invalid CLI flags, missing prompt, or invalid options. |
| `3` | `ExitLockOrStart` | Database lock conflict or core startup error. |
| `4` | `ExitNeedsAnswer` | Interactive request encountered under `--request-policy=fail`. |
| `5` | `ExitTimeout` | Turn exceeded `--timeout`. |
| `6` | `ExitCancelled` | Cancelled via SIGINT/SIGTERM or interrupted turn. |
