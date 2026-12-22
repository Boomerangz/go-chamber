# Antigravity (`agy` CLI)

Antigravity is an agent peer alongside Claude Code, Codex CLI, OpenCode, and Native.
Install the official Google Antigravity CLI (`agy`) on the backend's `PATH` and sign in
once with `agy login`:

```bash
curl -fsSL https://antigravity.google/cli/install.sh | bash
agy login
```

`go-chamber` runs the stock `agy` binary directly and never reads, extracts, or stores
user OAuth tokens or credential files from `~/.gemini/`, complying with the Google
Antigravity Additional Terms of Service. Disable the adapter completely at startup with
`-no-antigravity`. Custom per-agent environment variables (such as `HTTPS_PROXY`,
`NO_PROXY`, or write-only secret tokens) can be configured in **Settings → Agents & models
→ CLI environment variables**.

## Protocol & Capabilities

The consumed protocol baseline is **`agy 1.6.1`** (`Antigravity ACP Server 1.6.2`).
The adapter (`internal/adapters/antigravity`) drives three official CLI surfaces:

1. **Agent Client Protocol (`agy acp` over stdio, NDJSON JSON-RPC 2.0):**
   - Creates conversations (`session/new`), resumes persisted sessions (`session/load`
     with history replay deduplication), and branches conversations natively
     (`session/fork`).
   - Streams reasoning (`agent_thought_chunk`), assistant text (`agent_message_chunk`),
     tool invocations and unified diffs (`tool_call`, `tool_call_update`), plans
     (`plan`), automatic session titles (`session_info_update`), slash commands
     (`available_commands_update`), and per-turn token accounting (`usage_update`).
   - Supports inline base64 image attachments (`promptCapabilities.image`).
   - Switches model family (`configId: "model"`), reasoning effort
     (`configId: "thought_level"`: `low`, `medium`, `high`, `xhigh`), and execution
     mode (`configId: "mode"`: `plan`, `default`, `accept-edits`, `auto`) live via
     `session/set_config_option`.
   - Forwards interactive tool approval prompts (`session/request_permission`) to
     `go-chamber`'s request tray and cards. Session-wide approvals (`Allow for session`)
     are kept in adapter memory scoped strictly to that `NativeID` so user/project CLI
     settings on disk are never mutated.
   - Stops an active turn cleanly via `session/cancel` without killing the process.
2. **Subscription Quotas (`agy usage --json`):**
   - Maps personal 5-hour and weekly rate-limit buckets across Gemini and third-party
     model groups, as well as Google Workspace Team / PAYG shared quota buckets (which
     omit consumer reset timestamps), into `domain.QuotaSnapshot`.
   - Displays the subscription tier reported by ACP (`_meta.antigravity.tier.name`,
     e.g. `Google AI Pro` or `Google AI Ultra`) in **Accounts & quotas**.
3. **Model Catalog (`agy models` & ACP `configOptions`):**
   - Collapses effort-suffixed CLI variants (`gemini-4-neon-low`..`xhigh`,
     `gemini-4-carbon-low`..`high`, `gemini-helium-*`, `gemini-4-hydrogen-*`,
     `gemini-pro-orchestrator*`, `claude-opus-5-5-*`, `claude-sonnet-5-5-*`) into clean
     model families with per-family `Efforts` in the header model picker, cached in
     memory with a 15-minute TTL and explicit **Refresh models** bypass.

## Testing & Fixtures

- Recorded protocol transcripts from `agy 1.6.1` live in
  `internal/adapters/antigravity/testdata/`.
- Automated Playwright E2E scenarios (`e2e/tests/antigravity.spec.ts`) run against the
  deterministic `testutil/fakeagy` binary (`bin/fakes/agy`) with zero network traffic or
  subscription spend.
