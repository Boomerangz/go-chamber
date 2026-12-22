# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users
One developer — the owner — running their own coding agents. Primary scene: long working
sessions at a desktop, often several agents in parallel with a terminal alongside. Secondary
scenes: steering the same sessions from a phone, and from a remote desktop/browser away from the
host machine, or driving sessions programmatically via MCP, ACP, Headless CLI, and JSON-RPC SDK.

## Product Purpose
A local, single-user web UI, multi-agent supervisor, and built-in Native Go agent harness for
running Claude Code, Codex CLI, OpenCode, Antigravity (`agy`), and Native (Codex OAuth / OpenRouter) under one roof.
It streams agent turns, surfaces agent requests (permissions, questions, elicitations) for an
answer, shows subagents, hooks, quotas, model and effort, and hosts terminals, worktrees, Git
reviews, and project knowledge.
Success: the owner can drive, inspect, and supervise all agents without dropping into raw CLIs.

## Positioning
One place for Claude Code, Codex CLI, OpenCode, Antigravity, and Native, with one vocabulary
(Session / Turn / Item / Request / Quota) across agents, reachable from desktop, phone, remote
browser, and automation protocols (MCP with OAuth 2.0, ACP v1, Headless CLI, JSON-RPC SDK).
Stock CLIs run with the user's own login — no CLI tokens read or stored; one self-contained Go
binary with an offline embedded frontend.

## Operating Context
- Served by the local Go binary; frontend embedded; must work offline (no CDN assets).
- Stock CLI adapters: `claude -p` (stream-json), `codex app-server` (JSON-RPC), `opencode`, `agy acp` (ACP JSON-RPC).
- Native Go runtime: direct OpenAI-compatible Codex device OAuth and OpenRouter API key
  (separate write-only credentials, SQLite context storage).
- Additional launch surfaces: `go-chamber run` (headless CLI), `go-chamber acp` (ACP v1),
  `go-chamber rpc` / `POST /api/rpc` (SDK JSON-RPC), `/api/mcp` (Streamable HTTP MCP server +
  OAuth 2.0 PKCE/CIMD/DCR).
- UI copy is English; chat content is frequently Russian (Cyrillic must render well, including in
  monospace).
- Chat and terminal content are long-running, streamed, and dense (code, diffs, tool output).

## Capabilities and Constraints
- Sessions list grouped by folder plus standalone chats, pinned sessions, cross-session search,
  session references, cross-session messaging, and portable JSONL/ZIP export.
- Chat with streaming items (assistant, reasoning, user, tool, hook, subagent), request
  tray/cards with diff approvals, model & effort picker, model profiles, agent presets & command
  hooks, folder picker, quota widget, account panel, context/usage panel, and feedback ratings.
- Native harness tooling: file/patch/shell (`apply_patch`, persistent shell, background jobs,
  macOS read-only Seatbelt), `read_image`, `SKILL.md` catalog, opt-in `web_search`/`web_fetch`,
  `todo_write`, `update_plan`, `ask_user`, goals & schedule tools, MCP client (stdio/HTTP),
  and optional LibreOffice document conversion/recalculation.
- Developer workflows: Multi-run & Model Fusion across worktrees, Session Goals (with auditor &
  budgets), Scheduled Tasks (calendar/cron/`.agents/loops`), Changes Walkthrough, read-only &
  server-side Auto-review, GitHub.com/GitLab.com Issues & PRs board (checks, discussions, merge
  queue, Web Push merge watch), Project Knowledge (notes, tasks with dependencies, Markdown plans).
- Inspection & terminals: Workspace file browser with sandboxed HTML/PDF/Office previews,
  Trajectory Inspector, Diagnostics (`/diagnostics`), and docked/standalone xterm terminals
  (v1 WebSocket and v2 canonical `x/vt` + WebRTC DataChannels + OSC 133 predictions).
- Playwright e2e and Vitest tests bind to existing class names and roles; they must keep passing.
- Undecided: PWA/push polish scope.

## Evidence on Hand
No testimonials, customers or metrics exist; do not fabricate any.

## Product Principles
1. Supervision first: what the agent is doing and what it needs from me must be obvious at a glance.
2. Agent-neutral: Claude, Codex, OpenCode, Antigravity, and Native are peers; none is styled as the default.
3. Dense but calm: long sessions, lots of text — reduce fatigue, not information.
4. Same tool on every screen: desktop, phone and remote browser are equal citizens.

## Accessibility & Inclusion
Light and dark themes following the system setting are required. Respect reduced motion.
