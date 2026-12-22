# go-chamber

Локальный однопользовательский веб-UI для Claude Code, Codex CLI, OpenCode, Antigravity (`agy`) и нативного Go-агента.
Go-бэкенд (один бинарник, фронт встроен через `embed`) + React/Vite/TS в `web/`.
CLI-адаптеры запускают штатные процессы: `claude -p` (stream-json), `codex app-server`
(JSON-RPC), OpenCode, `agy acp` (ACP JSON-RPC). Их токены подписки не читаем — используется логин самого CLI.
Native работает напрямую через OpenAI-compatible протоколы: собственный device OAuth
Codex (отдельный credential file) и API key OpenRouter. Контекст хранится в SQLite;
настройка, каталоги моделей и границы возможностей описаны в `docs/native-runtime.md`.

## TDD
- Red → green → refactor. Продакшен-код пишется только под падающий тест.
- Баг-фикс начинается с теста, воспроизводящего баг.
- Изменение поведения без теста не принимается.

## DDD — слои, зависимости только внутрь
- `internal/domain` — сущности и value objects (Session, Turn, Item, AgentRequest,
  QuotaSnapshot, Worktree, Terminal), доменные события, инварианты.
  Без I/O, без внешних пакетов — только stdlib.
- `internal/app` — ядро оркестрации сессий (`Manager`, порты, `Worktrees`, `History`,
  `MessageQueue`, `Completer`, `DevPreviewRegistry`) и подпакеты по bounded contexts:
  `extensions`, `knowledge`, `sessionio`, `githost`, `review`, `multirun`, `scheduler`,
  `terminal`, `nativecore`. Границы и ацикличность проверяет `internal/arch_test.go`.
  Зависит только от `domain`.
- `internal/adapters/*` — реализации портов:
  - агенты и рантаймы: `claude`, `codex`, `opencode`, `antigravity`, `native`, `openai`, `router`;
  - инструменты и расширения Native: `nativetools`, `nettools`, `office`, `hooks`, `mcpclient`, `lsp`;
  - хранилище, ФС, Git и терминалы: `sqlite`, `fsys`, `git`, `githost`, `pty`, `terminalscreen`, `command`, `hostmonitor`;
  - транспорт и поверхности: `http` (модульные `RouteGroup` в `routes.go`), `hub`, `oauth`, `webpush`, `mcp`, `acp`, `headless`, `sdk`, `jsonrpc`, `sessionwait`.
  Протокольные типы CLI и внешних API не покидают свой адаптер: anti-corruption layer
  переводит их в доменные.
- `cmd/go-chamber` — composition root: единственное место, где адаптеры связываются с app
  (режимы `serve`, `run`, `acp`, `rpc`; документация — в `docs/README.md`, `docs/cli.md`,
  `docs/acp.md`, `docs/sdk.md`, `docs/extensions.md`, `docs/session-log-format.md`).
- Единый язык: Session / Turn / Item / Request / Quota — одинаково в коде, API и UI.

## SOLID
- Интерфейсы маленькие и объявляются на стороне потребителя (ISP, DIP).
- Новый агент — новый адаптер `AgentRuntime` без правок `domain`/`app` (OCP).
- Один пакет — одна причина изменения (SRP).
- Все реализации порта проходят общий контрактный тест (LSP).

## Пороги покрытия (гейт падает ниже)
Go-пороги задаёт и проверяет `scripts/coverage-gate`.
`make check` объединяет покрытие Go race-тестов и серверных сценариев Playwright.
`make go-cover` строит профиль только по Go-тестам, без браузера.

| Область | Порог |
|---|---|
| Web `src/stores`, `src/lib`, карточки запросов (Vitest) | ≥ 80% строк и ветвей |

## Мутационное тестирование
**Временно выключено из пайплайна** (`make check`) и из обязательных шагов агентов: вместе с
параллельными прогонами тестов агентов оно съедало всю память машины. Запускать только вручную
(`make mutate`), по одному, когда больше ничего не гоняется. Пороги и подводные камни gremlins/Stryker —
скилл `mutation-testing`. Код, который шлёт сигналы по списку процессов (`adapters/pty/session_*.go`),
под мутации не отдавать: мутант разослал SIGHUP чужим процессам пользователя.

## E2E
- Playwright против собранного бинарника с фейковыми CLI (`testutil/fakeclaude`,
  `testutil/fakecodex`) — детерминированно, без трат подписки.
- Каждая пользовательская фича — минимум один e2e-сценарий: чат со стримингом, permission,
  вопрос, субагент, квоты, обрыв + resume, терминал, worktree + diff, мобильный вьюпорт.
- Для небольших изменений запускай целевые Go- и Vitest-тесты. Если затронут
  браузерный сценарий, запускай соответствующую спецификацию Playwright.
- Полный браузерный набор запускай вместе с `make check` для важных пачек
  изменений и перед релизом.
- Перед релизом — ручной smoke на реальных `claude`/`codex` (`docs/smoke.md`).

## Контрактные тесты протоколов
- Golden-транскрипты реальных CLI лежат в `internal/adapters/*/testdata`.
- При обновлении версии CLI — перезаписать фикстуры и прогнать `scripts/codex-schema-check`.
- Источник истины для Codex — сгенерированная схема (`codex app-server generate-json-schema`),
  а не документация.

## Definition of Done
Целевые проверки проходят, для новой пользовательской фичи есть e2e-сценарий.
Для важных пачек изменений и релизов проходит `make check` с порогами покрытия,
линтерами, `tsc -b` и полным браузерным набором.

## Подводные камни
- Go-пакет `web` без тега `embedweb` отдаёт заглушку: `go test ./...` работает без
  `npm run build`, а `make build` встраивает настоящий `web/dist`.
