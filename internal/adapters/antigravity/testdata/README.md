# Antigravity (`agy`) Protocol Fixtures

Recorded on **2026-12-22** against stock `agy 1.6.1` (`Antigravity ACP Server 1.6.2`) in a disposable `/tmp` directory, with paths sanitized to `/workspace` and session IDs normalized.

## Files

- `acp-session.jsonl` — `initialize`, `session/new`, `session/set_config_option`, `session/fork`, and `session/prompt` notifications (`config_option_update`, `available_commands_update`, `usage_update`, `session_info_update`, `agent_thought_chunk`, `agent_message_chunk`, `tool_call`, `tool_call_update`, and `session/request_permission`).
- `acp-load.jsonl` — `session/load` history replay (`user_message_chunk`, `agent_message_chunk`, `tool_call`) followed by the `session/load` response.
- `usage-personal.json` — `agy usage --json` output for a personal subscription with 5-hour and weekly reset timestamps across Gemini and third-party model groups.
- `usage-workspace.json` — `agy usage --json` output for a Workspace shared-quota / credits account without consumer 5-hour or weekly reset timestamps.
- `models.txt` — raw `agy models` stdout including carriage-return TTY spinner frames before the model table.
