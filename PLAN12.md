# PLAN12 — Декомпозиция `internal/app` и `internal/adapters/http` по поддоменам

Связь с [PLAN.md](PLAN.md): пункт 12 макроплана (Волна 2, приоритет **P2**).

## Контекст и проблема

По состоянию на 18 декабря 2026 года архитектура `domain → app → adapters` держится
чисто, но два центральных пакета выросли до размеров, затрудняющих навигацию, ревью
и изоляцию тестов:

- **`internal/app`**: **22 289 prod LOC**, ~120 production-файлов (~245 файлов с тестами)
  в одном плоском пакете; общий неймспейс смешивает ядро сессий, Native runtime, GitHub/GitLab
  доску, планировщик, Multi-run/Fusion, терминалы, Project Knowledge, экспорт и настройки.
- **`internal/adapters/http`**: **6 395 prod LOC**, ~65 production-файлов, **185 маршрутов**
  на одном типе `*server` с гигантским конфигом `ServerConfig`.

## Цель и границы

Провести **поэтапную, безопасную декомпозицию** обоих пакетов на компактные подпакеты
по bounded contexts без изменения внешнего HTTP/WS/MCP/ACP/SDK-контракта, без снижения
порогов `scripts/coverage-gate` и без «большого взрыва» в одном гигантском PR.

### Инварианты (не нарушаются ни на одном шаге)

- Строгий ациклический граф импортов: `domain` ← `app` (ядро) ← `app/<subcontext>`
  (либо независимые `app/<subcontext>`, зависящие только от `domain` и маленьких портов).
- `internal/app/...` по-прежнему **не импортирует** `internal/adapters/...`.
- На каждом отдельном PR проходят `go test -race ./...`, `golangci-lint run ./...`,
  `scripts/coverage-gate` и целевые E2E.
- Никаких переименований HTTP-путей, JSON-полей, событий `EventBus` и имён таблиц SQLite.

---

## Целевая карта разбиения `internal/app`

Выделяем сначала **листовые** поддомены (минимальные обратные зависимости от `Manager`),
оставляя в корневом `internal/app` только ядро оркестрации сессий (`Manager`, `ports.go`,
`persist.go`, `steer.go`, `history.go`, `permission.go`, `origin.go`, `notify.go`).

| Новый подпакет | Что переносится из `internal/app` | Зависимости |
|---|---|---|
| `internal/app/extensions` | `tool_registry.go`, `hooks.go`, `command_registry.go`, `agent_presets.go`, `skills.go` | только `domain` + маленькие порты |
| `internal/app/knowledge` | `project_knowledge*.go`, `project_message_notes.go`, `feedback.go` | `domain` + порт чтения сессии |
| `internal/app/githost` | `git_board*.go`, `git_context_sources.go`, `pull_request*.go` | `domain` + порты `GitBoardHost`, `SessionReader`, `Notifier` |
| `internal/app/review` | `walkthrough*.go`, `native_review*.go`, `auto_review*.go`, `change_snapshot.go` | `domain` + порты `Git`, `Inference`, `SessionDriver` |
| `internal/app/multirun` | `multi_run*.go`, `fusion.go`, `auto_fusion.go` | `domain` + порты `Worktree`, `SessionDriver` |
| `internal/app/scheduler` | `scheduled_tasks.go`, `scheduled_launch.go`, `scheduled_loops.go`, `scheduled_cleanup.go` | `domain` + порты `Clock`, `SessionDriver`, `Worktree` |
| `internal/app/terminal` | `terminals.go`, `terminal_client.go`, `terminal_history.go`, `terminal_screen.go`, `scrollback.go`, `rtc_settings.go` | `domain` + `PTYFactory`, `TerminalScreen` |
| `internal/app/sessionio` | `sessionexport.go`, `sessionlog.go`, `sessionsearch.go`, `sessionrefs.go`, `sessionmessages.go`, `sessionfiles.go`, `trajectory.go`, `workspace_browser.go`, `office_documents.go` | `domain` + `EventLog`, `SessionRepo`, `WorkspaceFS` |
| `internal/app/nativecore` *(опционально, последний этап)* | `native_runtime.go`, `native_compaction*.go`, `native_context.go`, `native_goal*.go`, `native_jobs*.go`, `native_todo.go`, `native_plan.go`, `native_repeat.go`, `native_tool_clearing.go`, `native_turn_model.go`, `native_permission_*.go`, `native_model_settings.go`, `native_credentials.go`, `native_mcp.go`, `native_usage.go`, `native_web_settings.go`, `native_runtime_settings.go` | `domain`, `app/extensions` |

> **Принцип ISP на границах:** каждый подпакет объявляет у себя только нужные ему
> минимальные интерфейсы (`SessionLookup`, `TurnStarter` и т.п.), которые удовлетворяет
> `*app.Manager` в `cmd/go-chamber` (composition root) — так гарантируется отсутствие
> циклических импортов.

---

## Целевая карта разбиения `internal/adapters/http`

Вместо монолитной структуры `server` со всеми 185 хэндлерами и общим `ServerConfig`:

1. **Выделить общий слой транспортных примитивов** (в `internal/adapters/http/httpx` или
   внутри `internal/adapters/http` как минимальный базовый каркас):
   - JSON-кодирование/декодирование, маппинг ошибок, CSRF/auth middleware, лимиты тела,
     helper'ы для `Cache-Control` / `nosniff`.
2. **Сгруппировать маршруты в модульные регистраторы `RouteGroup` (`Mount(mux, auth)`):**
   - `sessions` (CRUD, archive, pin, rename, history, search, queue, complete, export, trajectory, feedback);
   - `native` (models, credentials, runtime/web settings, mcp, skills, permission rules, presets, jobs, goals, usage, child);
   - `gitboard` (issues/PRs board, discussions, labels, people, checks, merge/watch, context sources, walkthrough, review, worktrees);
   - `knowledge` (project knowledge, pins, dependencies, notes);
   - `multirun` (multi-run, fusion);
   - `scheduler` (scheduled tasks, loops);
   - `terminals` (terminals v1/v2, history, WebRTC signaling & diagnostics);
   - `workspace` (files, preview, office, images, folders);
   - `system` (ws, rpc, push, diagnostics, server_monitor, limits, oauth).
3. Каждая группа получает собственный компактный struct зависимостей (только нужные ей
   сервисы) и собственные unit-тесты без сборки всего `ServerConfig`.

---

## Инструментарий и гейты

- Проверить `scripts/coverage-gate`: правило `p ~ /^internal\/app(\/|$)/` уже даёт
  порог **90%** для всех подпакетов `internal/app/*`, а `p ~ /^internal\/adapters\//` —
  **80%** для всех подпакетов `internal/adapters/*`.
  **Риск:** при выделении маленького подпакета его локальное покрытие должно быть ≥ 90%
  (или ≥ 80% для `http/*`) самостоятельно, не «прикрываясь» средним по большому пакету.
  Поэтому на каждом шаге переносим соответствующие `*_test.go` вместе с кодом и сразу
  проверяем `make go-cover && scripts/coverage-gate coverage.out`.
- Добавить лёгкий архитектурный тест (`internal/arch_test.go` или `go list -deps`),
  фиксирующий запрет обратных импортов:
  - `internal/domain` не импортирует ничего вне stdlib;
  - `internal/app/...` не импортирует `internal/adapters/...` и `cmd/...`;
  - подпакеты `internal/app/*` не создают перекрёстных спагетти-связей.

## Поэтапный план (1 PR = 1 подпакет)

1. **Этап 0:** Добавить тест архитектурных границ (`go list -deps`) и зафиксировать
   базовый граф зависимостей.
2. **Этап 1 (`app/extensions`):** вынести `ToolRegistry`, `HookRunner`, `CommandRegistry`,
   `AgentPresets`, `Skills` (минимальная связность, высокая переиспользуемость в `PLAN4`/`PLAN5`).
3. **Этап 2 (`app/knowledge` и `app/sessionio`):** вынести `ProjectKnowledge`, `Feedback`,
   экспорт/поиск/trajectory/workspace/office.
4. **Этап 3 (`app/githost` и `app/review`):** вынести GitHub/GitLab доску, PR activity,
   Walkthrough и Auto-review.
5. **Этап 4 (`app/multirun`, `app/scheduler`, `app/terminal`):** вынести параллельные
   подсистемы и терминальный стек.
6. **Этап 5 (`adapters/http`):** разбить регистрацию 185 маршрутов на модульные `RouteGroup`
   с компактными конфигами зависимостей.
7. **Этап 6 (`app/nativecore` — опционально):** при желании отделить Native-рантайм
   от `Manager`, если после этапов 1–4 `internal/app` останется > 8K prod LOC.

## Критерии готовности

- Размер корневого `internal/app` снижен с ~22.3K LOC до ~5–8K prod LOC (ядро сессий
  и оркестрации).
- `internal/adapters/http` организован через независимые `RouteGroup` вместо одного
  монолитного `ServerConfig`.
- `make check` полностью зелёный, ни один порог `coverage-gate` не снижен, внешние
  контракты API/E2E на 100% сохранены.

## Оценка сложности

**L** суммарно, но идеально делится на 6–7 маленьких, безопасных, независимых PR
размера **S–M**.
