# Документация `go-chamber`

## Режимы запуска

| Команда | Назначение | Документация |
|---|---|---|
| `go-chamber` (или `go-chamber serve`) | Веб-UI / PWA, WebSocket/WebRTC терминалы, HTTP API, MCP-сервер (`/api/mcp`) и `POST /api/rpc` | [PRODUCT.md](../PRODUCT.md), [mcp.md](mcp.md), [terminal-v2.md](terminal-v2.md) |
| `go-chamber run [flags] [prompt]` | Headless CLI: одиночный ход с выводом `text`/`json`/`stream` и строгими exit codes | [cli.md](cli.md) |
| `go-chamber acp [flags]` | ACP v1 NDJSON JSON-RPC 2.0 сервер over stdio | [acp.md](acp.md) |
| `go-chamber rpc [flags]` | Версионируемый SDK JSON-RPC 2.0 over stdio (тот же контракт доступен на `POST /api/rpc`) | [sdk.md](sdk.md) |
| `go-chamber signal [flags]` | Zero-trust stateless WebRTC rendezvous-брокер для удалённого подключения CLI | [chamber-cli.md](chamber-cli.md) |
| `chamber [flags]` | Отдельный полноэкранный удалённый TUI/CLI клиент (мультисервер, WebRTC P2P + HTTP/WS fallback) | [chamber-cli.md](chamber-cli.md) |

## Карта документов

### Продукт, правила и планы
- [AGENTS.md](../AGENTS.md) — правила TDD, DDD, SOLID, пороги покрытия и E2E.
- [PRODUCT.md](../PRODUCT.md) — продуктовое позиционирование и принципы UI.
- [DESIGN.md](../DESIGN.md) — визуальные и UX-решения интерфейса.
- [PLAN.md](../PLAN.md) — макроплан развития (Волна 1 и Волна 2) со ссылками на `PLAN1.md`–`PLAN12.md`.

### Рантаймы и расширения
- [native-runtime.md](native-runtime.md) — Native Go-агент: авторизация, каталоги, инструменты, цели, расписания, документы, траектории, профили моделей.
- [extensions.md](extensions.md) — `ToolRegistry`, `HookRunner`, внешние command hooks, `CommandRegistry` и `AgentPresets`.
- [opencode.md](opencode.md) — интеграция с OpenCode CLI.
- [antigravity.md](antigravity.md) — интеграция с Google Antigravity CLI (`agy`).
- [native-openchamber-parity.md](native-openchamber-parity.md) — карта паритета возможностей с OpenChamber.

### Протоколы, хранение и эксплуатация
- [mcp.md](mcp.md) — встроенный MCP-сервер `/api/mcp`, OAuth 2.0 (PKCE/CIMD/DCR), инструменты и безопасность.
- [cli.md](cli.md) — Headless CLI (`go-chamber run`).
- [acp.md](acp.md) — ACP v1 сервер (`go-chamber acp`).
- [sdk.md](sdk.md) — SDK JSON-RPC (`go-chamber rpc` и `POST /api/rpc`).
- [session-log-format.md](session-log-format.md) — портативный формат экспорта `go-chamber-session` v1 (JSONL и ZIP).
- [terminal-v2.md](terminal-v2.md) — терминальный протокол v2 (канонический `x/vt`, WebRTC DataChannels, история, OSC 133 predictions).
- [diagnostics.md](diagnostics.md) — страница `/diagnostics` и метрики задержек HTTP/WS/WebRTC.
- [smoke.md](smoke.md) — чеклист ручного smoke перед релизом.

### Исторические ревью и аудиты
- [plan.md](plan.md) — первоначальный план создания проекта.
- [ux-audit.md](ux-audit.md), [frontend-audit.md](frontend-audit.md) — аудиты интерфейса.
- [review-2026-12.md](review-2026-12.md), [review-2026-12-followup.md](review-2026-12-followup.md) — декабрьские ревью 2026.
