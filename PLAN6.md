# PLAN6 — Поверхности запуска

Связь с [PLAN.md](PLAN.md): пункт 6 макроплана («Поверхности запуска»), приоритет P1,
зависимостей от других пунктов нет. План опирается на [PLAN1.md](PLAN1.md): общий
контракт расширений (`Extensions`, `AgentPresets`, `CommandRegistry`) и хосты событий
переиспользуются будущими поверхностями; при отсутствии PLAN1 поверхности работают на
текущих `Manager`/`AgentRuntime` и получают preset/команды аддитивно.

## Цель и границы

Цель — дать go-chamber три программные поверхности поверх существующего ядра, не
создавая второй движок сессий, второе хранилище и второй набор правил разрешений:

1. **Headless CLI** — `go-chamber run`: одна команда/скрипт запускает сессию (новую
   или существующую), отправляет один промпт, получает текст, JSON или поток
   нормализованных событий и код возврата. Без web-сервера и без открытия порта.
2. **ACP-сервер** — `go-chamber acp`: стандартный Agent Client Protocol поверх
   JSON-RPC 2.0/stdio, чтобы редакторы и автоматические ACP-клиенты могли создавать,
   загружать и вести постоянные сессии go-chamber, отвечать на permission-запросы и
   получать семантические `session/update`.
3. **Программный SDK/JSON-RPC API** — `go-chamber rpc` (JSON-RPC 2.0 NDJSON по stdio)
   для встраивания go-chamber в скрипты и приложения; в качестве дополнительного
   тонкого транспорта — тот же диспатчер на существующем HTTP-сервере (`POST
   /api/rpc`) под уже существующей токен-аутентификацией, с потоком событий через
   существующий `/api/ws`.

Общая основа: выделенный из `cmd/go-chamber/main.go` composition core, единый
`app.Manager`, `EventBus`/`EventLog` (`hub.NewLogged`), SQLite, `AgentRuntime` и
правила `domain`. Все поверхности — тонкие адаптеры: они не запускают CLI-агентов
напрямую, не читают БД в обход репозиториев и не отвечают на запросы агентов в обход
`Manager.RespondRequest`.

### Что осознанно не делаем

- Desktop-приложение, SSH exec hosts, i18n, TTS/voice, IM-коннекторы, LiveShare,
  marketplace, новых LLM-провайдеров, sandbox.
- Новое хранилище, второй `Manager`, отдельный журнал сессий или свой формат
  событий. Внешние ID сессий — это существующий `domain.SessionID`.
- Интерактивный TUI/REPL и полноценный диалог подтверждений в headless; headless —
  one-shot, неинтерактивный по умолчанию.
- Второй MCP-сервер и дублирование MCP-инструментов в JSON-RPC. MCP остаётся
  HTTP-протоколом для других агентов; SDK/ACP/headless не обязаны говорить на MCP.
- Изменение существующих HTTP REST/WS-контрактов UI и инструментов MCP.
- Новый сетевой порт для ACP/headless/SDK stdio; OAuth-токены по-прежнему открывают
  только `/api/mcp`.

### Чем headless отличается от MCP-сервера

| | MCP-сервер (`/api/mcp`) | Headless CLI (`run`) | ACP (`acp`) | SDK (`rpc`) |
|---|---|---|---|---|
| Кому | другому агенту как tool-сервер | человеку/скрипту/CI | ACP-клиенту (редактору, субагенту) | программе-хосту |
| Транспорт | Streamable HTTP внутри web-сервера | локальный процесс, stdout/stderr | JSON-RPC stdio | JSON-RPC stdio (+ опционально HTTP) |
| Аутентификация | токен/OAuth, отдельные `-mcp-allow-*` | ОС-пользователь + lock data-dir | ОС-пользователь + lock data-dir | ОС-пользователь + lock; HTTP — токен web |
| Модель вызова | tools: `start_session`/`send_message`/`wait`/`read_session`/… | один запуск = создать/resume сессию → один ход → выход | `session/new|load` → `session/prompt` → updates/permission → ответ | версионированные методы `session.*`/`turn.wait`/`request.*` + notifications |
| Поток событий | нет (прогресс `wait` + polling/read) | `--output stream` (NDJSON `domain.Event`) | `session/update` | `session.event` notifications / `/api/ws` |
| Разрешения | по умолчанию нельзя выдавать (если не `-mcp-allow-approvals`), `DelegateMayDrive` | никогда не авто-разрешает; `--request-policy` | `session/request_permission` клиенту | клиент отвечает `request.respond` |
| Зачем | удалённый/чужой агент управляет сессиями | автоматизация и скрипты | стандартная интеграция с редакторами/ACP | точное программное встраивание |

## Текущее состояние по коду

Факты по прочитанному коду:

### Composition root и запуск

- `cmd/go-chamber/main.go` — единственная точка сборки адаптеров и `app`. Сейчас это
  один `run(ctx, args, out) error` (~484 строки) без подкоманд: `flag.NewFlagSet`,
  флаги `-addr` (по умолчанию `127.0.0.1:7777`), `-data` (`~/.go-chamber`),
  `-terminal-v2`, `-tmux`, `-native-mcp`, `-native-codex-auth`,
  `-native-codex-url`, `-native-openrouter-url`, `-native-openrouter-key-file`,
  `-native-goal-auditor`, `-native-read-only-shell`, `-codex-idle-timeout`,
  `-idle-timeout`, `-git-merge-watch-interval`, `-mcp-allow-approvals`,
  `-mcp-allow-commands`, `-mcp-allow-auto-review`, `-no-claude`, `-no-opencode`,
  `-public-url`.
- `main()` использует `signal.NotifyContext(context.Background(), os.Interrupt,
  syscall.SIGTERM)` и на любой ошибке печатает `go-chamber: <err>` в stderr и делает
  `os.Exit(1)`; отдельных кодов возврата нет.
- `-data` приводится к абсолютному пути, создаётся `os.MkdirAll(..., 0o700)`, затем
  `lockDataDir` (`cmd/go-chamber/lock.go`) берёт неблокирующий `flock` на
  `<data>/lock`; второй процесс на том же data-dir падает с «another go-chamber is
  running on …» до открытия БД. Замок снимается смертью процесса.
- `tokenFile` (`cmd/go-chamber/startup.go`) читает/создаёт `<data>/token` (32
  случайных байта hex, `0o600`); `announce` печатает URL с `?token=` только если токен
  только что создан или stdout — терминал. Предупреждение о plain HTTP вне loopback
  печатается в stderr.
- В `run` жёстко связаны: `sqlite.Open(<data>/go-chamber.db)`, `hub.NewLogged(
  store.Events(), ...)`, фабрики `claude`/`codex`/`opencode`/`native`, `router.Router`,
  `nativeMCPSettings`, `nativePermissionRules`, `nativeRuntimeSettings`,
  `nativeUsage`, `projectKnowledge`, `Terminals`, `Manager`, `Worktrees`, `Restore`,
  `webpush`, `Notifications`, MCP-сервер, OAuth, `MessageQueue`, `ScheduledTasks`,
  merge watcher, `GitBoard` и `httpapi.NewServer` со всеми сервисами.
- `run` уже используется тестами (`main_test.go`, `native_test.go`, `mcp_test.go`)
  как точка входа сервера; ломать его сигнатуру/поведение по умолчанию нельзя.

### Домен, `Manager` и события

- `internal/domain/session.go`: `Session`/`SessionSnapshot` (ID, Agent, Cwd, NativeID,
  ParentID, ForkOf, Status, Title, PermissionMode, ApprovalReviewer, Model, Effort,
  Worktree, ArchivedAt, Seen, Goal, BackgroundTasks…). Агенты: `claude`, `codex`,
  `opencode`, `native`.
- `internal/domain/item.go`: `Item` и `ItemKind` (`user_message`,
  `assistant_message`, `reasoning`, `tool_call`, `command`, `file_change`, `subagent`,
  `plan`, `error`, `hook`, `decision`), статусы `pending/streaming/completed/failed/
  stopped`. `domain.Item` имеет JSON-теги и уже используется в UI/событиях.
- `internal/domain/event.go`: нормализованные `Event` c `Seq`, `SessionID`, `Type`,
  payload (`Session`, `Item`, `Delta`, `Request`, `Result`, `Subagent`, `Quota`,
  `Usage`, `Title`, `BackgroundCount`, `Goal`, `Review`). Типы: `turn.started`,
  `turn.ended`, `item.updated`, `text.delta`, `request.opened/resolved`,
  `session.state`, `session.removed`, `usage`, `goal`, `background.work`,
  `subagent.spawned`, `session.title` и др.
- `internal/domain/request.go`: `Request` (`permission`, `question`, `elicitation`;
  `pending/resolved/stale`, `Payload`, `Gist()`). `RequestQuestion` приходит из
  `ask_user` (Native) / `AskUserQuestion` (Claude) / `requestUserInput` (Codex).
- `internal/domain/permission.go`, `delegate.go`: режимы по агентам
  (`claude`: `default/acceptEdits/plan/bypassPermissions`; `codex`/`native`:
  `read-only/auto/full-access`; OpenCode режим не принимает), `UnboundedPermissionMode`
  и `DelegateMayDrive` (политика MCP для недоверенных клиентов). `SetPermissionMode`
  меняет режим сессии; `SetModel` проверяет форму выбора.
- `internal/app/manager.go`: `Manager` — единственная точка исполнения сессий.
  Публичные методы: `CreateSession`, `ListSessions`, `GetSession`, `Restore`,
  `SendMessage`/`SendInput`, `Steer`, `Interrupt`, `StopTask`, `RespondRequest`,
  `PendingRequests`, `SetModel`, `SetPermissionMode`, `SetApprovalReviewer`, `Models`,
  `ModelsInFolder`, `RefreshModels`, `Quotas`, `Continue`, `Fork`/`ForkTo`,
  `ArchiveSession`/`DeleteSession`, `RenameSession` и др. `SendMessage` начинает
  новый ход и отказывает, если ход уже идёт; `Steer` дописывает в активный ход или
  начинает новый; `Interrupt` без runtime возвращает `ErrNoRuntime`.
- `Manager` публикует события в `EventBus` (`hub.Hub`) и пишет их в `EventLog`
  (`store.Events()`), присваивая `Seq` per-session. `hub.NewLogged` хранит
  буфер только для потерянных событий (256), `History`/`LastSeq` читают из SQLite;
  `Subscribe()` даёт `Events()`/`Lagged()`/`Done()`/`Close()`. `Manager` не
  экспортирует метод ожидания хода и не даёт подписку на события — его события
  потребляют адаптеры через `hub`.
- `app.WithOrigin(ctx, domain.OriginMCP)` помечает сообщения/решения MCP: они не
  считаются просмотренными владельцем и помечаются в транскрипте (`OriginMCP`,
  `OriginAutoReview`, `OriginScheduled`). Для новых локальных поверхностей пока
  отдельного origin нет.
- `ManagerConfig` уже зависит от портов (`SessionRepo`, `RuntimeFactory`,
  `EventBus`, `EventHistory`, `EventLog` через `History`, `NativeGoals`, `Titlers`,
  `Erasers`, `Folders`, `CLIs`), поэтому его можно собрать без HTTP/UI-подсистем.

### MCP-сервер

- `internal/adapters/mcp/server.go`: MCP поверх `/api/mcp` (streamable HTTP),
  инструменты `list_sessions`, `start_session`, `send_message`, `wait`,
  `read_session`, `answer_request`, `interrupt`, `get_diff`, опционально
  `run_command` при `-mcp-allow-commands`; ресурсы `chamber://sessions/{id}` и diff;
  `Watch` подписывается на `hub` и шлёт `resources/updated`.
- `send_message` использует `Manager.Steer` и возвращает `since_seq`; `wait`
  (`internal/adapters/mcp/wait.go`) подписывается на hub до чтения истории, сам
  реализует `check`/`sleep`, таймаут по умолчанию 2 мин, максимум 30 мин,
  `needs_answer` при открытом запросе; `read_session`
  (`internal/adapters/mcp/transcript.go`) сам сворачивает `[]domain.Event` в
  транскрипт (`fold`, `final`, `activity`, `render`, `line`). Этот fold — чистая
  логика, сейчас запертая в MCP-адаптере.
- Безопасность MCP: `domain.DelegateMayDrive` и `-mcp-allow-approvals`,
  `-mcp-allow-auto-review`; без флага MCP-клиент может только отклонять запросы
  (вопросы разрешено принимать); `start_session` отклоняет OpenCode,
  `bypassPermissions`/`full-access` и неосторожные режимы в home; `run_command`
  только с явным флагом. Это политика для недоверенных/удалённых клиентов.
- Аутентификация MCP — токен web или OAuth (OAuth-токены открывают только
  `/api/mcp`).

### HTTP API, события, UI

- `internal/adapters/http/server.go`: `http.NewServer(Config)` собирает `http.ServeMux`
  со всеми маршрутами; middleware `auth` проверяет cookie `gc_token` или
  `Authorization: Bearer <token>` (constant-time), `?token=` логинит и ставит
  cookie, `sameOrigin` защищает небезопасные методы браузера от cross-origin,
  `OAuth` пропускает публичные пути и `/api/mcp` по OAuth-токенам. Все `/api/*`
  требуют токен/cookie, кроме специально обработанных путей.
- `internal/adapters/http/sessions.go` и соседние файлы: REST-маршруты
  `GET/POST /api/sessions`, `POST /api/sessions/{id}/messages|steer|interrupt|fork|
  model|permission-mode|approval-reviewer`, `POST /api/sessions/{id}/requests/{id}`,
  `GET /api/sessions/{id}/events?since=`, `GET /api/requests`, `/api/agents/{agent}/
  models`, `/api/chats`, `/api/complete/...`, `/api/native/...`, `/api/terminal...`,
  `/api/issues/...` и т.д.; ошибки `fail` маппятся в HTTP-статусы (404/400/409/422/
  501/500).
- `internal/adapters/http/ws.go`: `GET /api/ws` отдаёт `server.version`,
  `presence` и все события `hub` (JSON `domain.Event`), требует аутентификацию
  middleware (cookie или Bearer) и same-origin; это существующий поток событий UI,
  не версионированный SDK-транспорт, но пригодный для повторного использования.
- `internal/adapters/http/server.go` также монтирует `/api/mcp` и OAuth; отдельных
  JSON-RPC-методов SDK/ACP нет.

### Документация, тесты, инфраструктура

- README.md в корне нет; есть `AGENTS.md`, `PRODUCT.md`, `DESIGN.md`,
  `docs/mcp.md`, `docs/native-runtime.md`, `docs/opencode.md`, `docs/smoke.md` и др.
  Документация новых поверхностей должна появиться отдельными `docs/*.md`.
- SQLite миграции последние `0052_rtc_settings.sql`; для PLAN6 новых таблиц/колонок
  не требуется — сессии и события уже хранятся и переживают рестарт.
- Тесты: `cmd/go-chamber/*_test.go` гоняют `run` с реальным HTTP и
  fake OpenAI-совместимым провайдером (`native_test.go`), MCP-клиентом (`mcp_test.go`),
  проверяют lock/token (`main_test.go`, `lock_test.go`). `testutil/fakeclaude`,
  `testutil/fakecodex`, `testutil/fakeopencode` эмулируют CLI-протоколы (режимы
  `echo`, `permission`, `question`, `auto`, ...); e2e Playwright запускает
  собранный бинарник с этими фейками в `PATH` и `e2e/fixtures/native-provider.mjs`.
- Порог покрытия `scripts/coverage-gate`: `internal/domain` ≥95%, `internal/app` ≥90%,
  `internal/adapters/*` ≥80%, total ≥85%; новые пакеты адаптеров обязаны его держать.

### Чего сейчас нет

- Подкоманд и headless-режима; `run` всегда поднимает web-сервер и слушает порт.
- ACP-пакета/сервера и JSON-RPC stdio-транспорта.
- SDK/JSON-RPC API, версионирования, подписки на события, машинных кодов ошибок.
- Общего composition core для не-web режимов: сборка фабрик/настроек Native/Manager
  живёт только внутри `run` вместе с HTTP/OAuth/терминалами/расписаниями.
- Переиспользуемого fold/транскрипта (находится в `internal/adapters/mcp/transcript.go`)
  и общего ожидания хода (логика в `internal/adapters/mcp/wait.go`).
- Политики неинтерактивных permission/question-запросов для one-shot запуска.

## Детальный дизайн

### Общая модель сессий и слоёв

```
cmd/go-chamber (composition root)
  ├─ serve: core + HTTP/WS UI + MCP + OAuth + terminals + schedules + push
  ├─ run:   core + headless.Runner (без сервера, без токена)
  ├─ acp:   core + acp.Server (stdio JSON-RPC)
  └─ rpc:   core + sdk.Server (stdio JSON-RPC)
                 │
                 ├─ internal/app.Manager (сессии, ходы, запросы, события)
                 ├─ internal/adapters/hub (EventBus/EventLog, Subscribe/History/LastSeq)
                 ├─ internal/adapters/sqlite (SessionRepo/EventLog/NativeGoals/Settings)
                 └─ internal/adapters/{claude,codex,opencode,native,router}
```

- **Единственный исполнитель** — `app.Manager`. Все поверхности вызывают его методы
  (`CreateSession`, `GetSession`, `ListSessions`, `SendMessage`/`SendInput`, `Steer`,
  `Interrupt`, `RespondRequest`, `PendingRequests`, `SetModel`,
  `SetPermissionMode`, `Restore`). Runtime-процессы, субагенты, очереди, состояние
  сессии, SQLite и event log остаются общими.
- **Единственный формат наблюдения** — `domain.Event`/`domain.Item`/`domain.Request`
  из `EventLog` и `hub`. ACP/SDK/headless только маппят его в свой протокол вывода.
  Для versioned SDK конверт `domain.Event` входит в контракт (см. версионирование).
- **Идентификаторы**: `domain.SessionID` используется как `sessionId` во всех
  поверхностях, включая ACP и SDK; отдельного маппинга ACP-сессий нет. `NativeID`
  остаётся внутренним идентификатором CLI-агента и не выставляется наружу.
- **Запросы разрешений/вопросов** всегда идут через `Manager.PendingRequests` и
  `Manager.RespondRequest(ctx, sessionID, requestID, app.RequestAnswer)`. Ни одна
  поверхность не отвечает агенту напрямую и не обходит `RequestAnswer`
  (`Allow`, `Message`, `AllowForSession`, `Answers`, `Content`).
- **Права**: локальные поверхности (`run`/`acp`/`rpc` по stdio) запускаются тем же
  ОС-пользователем, что и сервер, и считаются owner-доступом (как web UI), а не
  «другим агентом» как MCP. Поэтому `DelegateMayDrive`/`-mcp-allow-*` к ним не
  применяются; но и автоматического `Allow` они не дают: запрос всегда
  показывается клиенту/отклоняется по явной политике. `session.create`/CLI-флаги
  `permissionMode` проходят обычную валидацию `domain.AcceptsPermissionMode`;
  `bypassPermissions`/`full-access` допустимы только как явный выбор владельца.
  Для `POST /api/rpc` используется мастер-токен web (та же owner-авторитетом);
  OAuth-токены (только MCP) на `/api/rpc` не допускаются.
- **Origin**: для новых поверхностей в v1 оставляем пустой origin (действие
  владельца), чтобы не менять UI и не помечать сообщения как «via MCP». Если позже
  появится недоверенный удалённый SDK-клиент с отдельной авторизацией, для него
  вводятся свой `domain.Origin` и политика `DelegateMayDrive` (см. открытые
  вопросы).
- **Долговечность**: `core` вызывает `Manager.Restore(ctx)` как web-сервер, чтобы
  нормализовать статусы после падения/остановки (`running` → `interrupted`,
  `idle` → `detached`, stale requests закрываются) и восстановить цели Native.
  `Run`/`Acp`/`Rpc` завершают работу `Manager.Close()`, фабрик и `store.Close()`.
- **Общие слои**:

| Где | Что |
|---|---|
| `internal/domain/transcript.go` | вынесенные из `mcp/transcript.go` чистые функции сворачивания событий (`Fold`, `Final`, `Activity`, `Render`, `Line`); используется MCP, headless, ACP `session/load`, SDK `turn.wait` |
| `internal/adapters/jsonrpc` | минимальный NDJSON JSON-RPC 2.0 peer: framing по строкам без лимита scanner, корреляция id, requests/notifications/responses, конкурентная обработка запросов, cancellation, ошибки; без доменных типов |
| `internal/adapters/sessionwait` | общий wait/check поверх `hub` + `Sessions` (GetSession/PendingRequests) с `since_seq`, `needs_answer`, таймаутом, recheck и lag; MCP `wait` и SDK `turn.wait`/headless используют его, не копируя логику |
| `internal/adapters/headless` | раннер one-shot запуска: создание/resume сессии, отправка промпта, ожидание, политика запросов, форматирование text/json/stream, коды выхода |
| `internal/adapters/acp` | ACP-сервер: типы протокола ACP изолированы здесь, маппинг `domain.Event`/`Request` → `session/update`/`session/request_permission`, `session/load`, cancel |
| `internal/adapters/sdk` | JSON-RPC SDK: типы запросов/ответов/уведомлений, методы, подписки, ошибки, версия протокола; независим от транспорта (stdio/HTTP) |
| `internal/adapters/http/rpc.go` | опциональная точка монтирования SDK-диспатчера на существующем HTTP-сервере; без новой аутентификации/стрима |
| `cmd/go-chamber` | `main.go` (диспетчер команд/коды выхода), `flags.go` (общие runtime-флаги), `core.go` (composition core), `server.go` (существующий serve), `headless.go`, `acp.go`, `rpc.go` |

Типы протоколов (ACP wire, SDK wire) не покидают свои адаптеры; `domain`/`app`
не знают о JSON-RPC/ACP.

### Composition core, подкоманды и флаги

1. **Разделить `cmd/go-chamber/main.go`** на:
   - `flags.go`: общая функция регистрации runtime-флагов и структура `runtimeOptions`
     (`DataDir`, `NativeMCP`, `NativeCodexAuth`, `NativeCodexURL`,
     `NativeOpenRouterURL`, `NativeOpenRouterKey`, `NativeGoalAuditor`,
     `NativeReadOnlyShell`, `NoClaude`, `NoOpenCode`, `IdleTimeout`,
     `CodexIdleTimeout`). Web-сервер добавляет свои флаги (`-addr`, `-tmux`,
     `-terminal-v2`, `-mcp-allow-*`, `-public-url`, `-git-merge-watch-interval`).
     Одно описание флагов, чтобы headless/ACP/SDK видели те же ключи и
     fake provider работал одинаково.
   - `core.go`: `buildCore(ctx, opts) (*core, error)`:
     - `filepath.Abs` + `MkdirAll(0o700)` для `-data`;
     - `lockDataDir(data)` (exclusive flock) — **до** открытия БД; если занят,
       возвращается ошибка «another go-chamber is running on …»;
     - `sqlite.Open(<data>/go-chamber.db)`;
     - `hub.NewLogged(store.Events(), ...)`;
     - фабрики/`router.Router` (с теми же `-no-claude`/`-no-opencode`, native
       providers, MCP settings, permission rules, usage, runtime settings,
       project knowledge, `SkillCommands`, `Instructions`, `StartChild`);
     - `app.Manager` с `Repo`, `Runtimes`, `Bus`, `History`, `NativeGoals`,
       `ChatFolders`, `ChatDefaults`, `Accounts`, `Quotas`, `QuotaProvider`,
       `Models`, `IdleTimeout`, `CodexIdleTimeout`, `Logf` (stderr), `Titlers`,
       `Eraser`, `Folders`, `CLIs`; терминалы в core не обязательны (поле
       `nil` безопасно — `ManagerConfig.Terminals` опционален), либо core
       принимает уже готовый `Terminals` из serve;
     - `Worktrees` (корень `<data>/worktrees`, `git.Repo{}`, `fsys.Reader{}`,
       `Terminals: nil` в не-serve режимах) и `nativeFactory.StartChild` для
       Native-субагентов;
     - `Manager.Restore(ctx)`; возвращает `core` с `Close()` в порядке
       `Manager.Close` → фабрики → `store.Close` → lock.
     - `serve` дополнительно поднимает `Terminals`, `webpush`, `Notifications`,
       MCP, OAuth, `MessageQueue`, `ScheduledTasks`, merge watcher/`GitBoard`,
       `History`, `httpapi.NewServer`.
   - `main.go`: разбор первого аргумента:
     - нет аргументов или первый аргумент начинается с `-` (и `-h/--help` без
       подкоманды) → существующий режим `serve` (полная обратная совместимость;
       можно также принять явный `serve`);
     - `run …` → headless;
     - `acp …` → ACP stdio;
     - `rpc …` → SDK stdio;
     - неизвестное слово → usage error (код 2).
     `main` вызывает `execute(ctx, args, stdin, stdout, stderr) int`, печатает
     ошибку в stderr и выбирает код; существующая функция `run(ctx,args,out) error`
     сохраняется для текущих тестов serve (делегирует в serve).
   - **Коды выхода** (общие для CLI): `0` успех; `1` ошибка runtime/внутренняя/турн
     с `IsError`; `2` ошибка аргументов/валидации/папки/режима; `3` data-dir занят
     или ошибка старта/блокировки; `4` нужен ответ человека (`--request-policy=fail`
     и открытый request); `5` таймаут `--timeout`; `6` отмена/остановка
     (SIGINT/SIGTERM или `TurnResult.Stopped`/`InterruptionReason`).
   - **Сигналы**: `signal.NotifyContext` как сейчас; при отмене контекста в
     `run`/`acp`/`rpc` — `Manager.Interrupt` с отдельным 2-секундным контекстом,
     короткое ожидание `turn.ended` (до ~5 с), затем `core.Close()`. Повторный
     SIGINT/SIGTERM — немедленный выход (отдельный signal channel с `signal.Stop`).
   - **stdout — только полезный вывод**: в `acp`/`rpc` — только JSON-RPC/NDJSON
     кадры; в `run` — только выбранный формат. Все логи, предупреждения,
     `Logf`, ошибки фабрик и startup-сообщения — в stderr. `announce`/токен в
     не-serve режимах не вызываются.
   - **Lock/token**:
     - `run`/`acp`/`rpc` берут тот же `<data>/lock`; параллельный запуск с
       web-сервером на том же `-data` запрещён и даёт понятную ошибку с подсказкой
       использовать другой `-data` или (для SDK) `/api/rpc` работающего сервера.
     - токен создаёт/читает/печатает только `serve`; `run`/`acp`/`rpc` не создают
       `token` и не читают его (не нужен для stdio), не открывают порт и не
       логируют секреты.
     - существующий data-dir с сессиями/событиями читается и дописывается как
       обычно; новые поверхности не требуют миграций.

### 1. Headless CLI (`go-chamber run`)

**Назначение**: выполнить один ход в go-chamber-сессии из скрипта без web-сервера.

Синтаксис:

```sh
go-chamber run [flags] [PROMPT | -]
```

- `PROMPT` — единственный позиционный аргумент; `-` или отсутствие аргумента при
  не-TTY stdin → прочитать промпт из stdin (ограничение, например 4 MiB, с
  ошибкой при превышении). Пустой промпт → код 2.
- Флаги:
  - `-agent claude|codex|opencode|native` — обязателен для новой сессии; для
    `-session` необязателен, но если задан, должен совпадать с агентом сессии.
  - `-cwd DIR` — рабочая папка для новой сессии (по умолчанию текущая, приводится
    к абсолютному пути; проверяется существование через `Folders`/`os.Stat`).
  - `-session ID` — resume существующей сессии по `domain.SessionID` (не начинать
    новую); `-cwd`, если задан, должен совпадать; `-agent` не может менять агента.
  - `-model MODEL`, `-effort EFFORT` — применить к сессии до хода через
    `SetModel`; для resume — тоже явное изменение настроек (как в UI).
  - `-permission-mode MODE` — применить через `SetPermissionMode`
    (`domain.AcceptsPermissionMode`); по умолчанию режим не меняется.
  - `-output text|json|stream` — формат stdout (по умолчанию `text`).
  - `-request-policy fail|deny` — что делать при `request.opened` (по умолчанию
    `fail`): `fail` — не отвечать, остановить ход `Interrupt`, показать запрос в
    stderr/json и выйти с кодом 4; `deny` — ответить
    `RequestAnswer{Allow:false, Message:"denied by headless request policy"}` и
    продолжить ход. Автоматического `allow` нет.
  - `-timeout DURATION` — общий таймаут хода (0 — без таймаута; по истечении —
    `Interrupt`, короткое ожидание, выход 5).
  - общие runtime-флаги (`-data`, native-флаги, `-no-claude`, `-no-opencode`,
    `-idle-timeout`, `-codex-idle-timeout`).
  - серверные флаги (`-addr`, `-tmux`, `-mcp-*`, `-public-url`) не принимаются —
    ошибка `flag provided but not defined`, чтобы не создавать иллюзию сервера.

**Поведение**:

1. Построить `core` (lock data-dir, store, hub, factories, `Manager.Restore`).
2. Если `-session` задан — `Manager.GetSession`; применить явные `-model/-effort/
   -permission-mode`, проверить совпадение `-agent`/`-cwd`; иначе
   `Manager.CreateSession(agent, cwd)` и применить настройки. Ошибки валидации
   до создания или после него возвращают код 2/1; при неудаче настройки после
   создания сессия остаётся (как в HTTP/MCP) — документировать.
3. Подписаться на `hub` до отправки (зафиксировать `baseline := events.LastSeq(id)`).
4. `Manager.SendMessage` (или `SendInput` при изображениях, если они появятся);
   в text/json режиме писать `session id` в stderr (например,
   `session: <id>`), чтобы скрипт мог использовать `-session`.
5. Ждать `turn.ended` для этой сессии через общий wait/подписку, обрабатывая
   `request.opened` по `-request-policy`, `turn.ended.Result` и `ctx.Done()`.
   События только для этой сессии; `outlives`-фоновые задачи не продлевают
   ожидание (см. открытые вопросы).
6. Вывести результат:
   - `text`: `final` (последнее `assistant_message` / `TurnResult.Text`) в stdout
     + `\n`, ошибки/предупреждения в stderr; если `TurnResult.IsError` или
     прервано — код 1/6.
   - `json`: один JSON-объект в stdout:
     `{"sessionId","status","final","error","result","requests"}` где `result` —
     `domain.TurnResult`, `requests` — сведения о запросе при коде 4;
     `status` — итоговый `SessionSnapshot.Status` / `needs_answer`.
   - `stream`: NDJSON-строки `domain.Event` (как `/api/sessions/{id}/events`),
     начиная с событий после `baseline`; `turn.ended` несёт `result`; при
     `hub.Lagged()` — догрузить пропущенные события из `History` по последнему
     выведенному `seq` и продолжить без дублей.
7. Закрыть `core` (в defer): `Manager.Close` останавливает runtime, `core.Close`
   закрывает store/lock.

**Ошибки и коды**: ошибки use case из `Manager` маппятся в коды (2 — invalid
agent/cwd/model/permission mode/пустой промпт; 3 — lock; 4 — request policy fail;
5 — timeout; 6 — сигнал/Stopped; 1 — ошибка CLI/runtime/IsError). Текст ошибки
печатается в stderr с префиксом `go-chamber:`, в JSON-режиме также в поле `error`.

**Чего нет в v1**: интерактивного подтверждения в TTY, многоходового REPL,
ожидания фоновых задач/субагентов после `turn.ended`, изображений/вложений,
смены агента у существующей сессии, проксирования в уже запущенный web-сервер.

### 2. ACP-сервер (`go-chamber acp`)

**Назначение**: автоматизационный ACP v1 сервер для редакторов и внешних
ACP-клиентов; stdio JSON-RPC 2.0 NDJSON, stdout — только кадры протокола.

Запуск: `go-chamber acp [flags]`, флаги: общие runtime-флаги + `-agent
native|claude|codex|opencode` (по умолчанию `native` — встроенный, не требует
внешнего CLI для нового session/new), `-model`, `-effort`, `-permission-mode`
(применяются только к новым `session/new`; загруженная сессия сохраняет свои
настройки). Lock/seed `core` как в headless; без web-сервера и токена.

**Транспорт и жизненный цикл**:

- NDJSON JSON-RPC 2.0: один объект на строку; поддержка входящих запросов и
  уведомлений; сервер сам инициирует `session/request_permission` к клиенту и
  коррелирует ответ по `id`; одновременно можно вести несколько сессий, один
  `session/prompt` на сессию за раз (Manager всё равно не даст второй активный ход).
- При EOF/закрытии pipe или сигнале — отменить активные ходы (`Interrupt`),
  ответить на висящие permission-запросы отказом/отменой, `core.Close()`, выйти 0
  (EOF) / кодом сигнала.

**Методы**:

| Метод | Как работает в go-chamber |
|---|---|
| `initialize` | Возвращает `protocolVersion` ACP (1), `agentInfo{name:"go-chamber", version:<hash бинарника>}`, `agentCapabilities`: `loadSession: true`, `promptCapabilities{image:false, audio:false, embeddedContext:false}`, `mcpCapabilities` без заявленных возможностей; `authMethods: []`. Клиентские capabilities не требуют клиентских fs/terminal-вызовов. |
| `authenticate` | No-op успех: сервер запущен владельцем на его машине, отдельной аутентификации нет. |
| `session/new {cwd, mcpServers?}` | Проверить `cwd` (абсолютный существующий каталог). `mcpServers` непустой → `-32602`/`unsupported` (MCP-серверы задаются настройками Native в go-chamber, а не per-session ACP-полем). `Manager.CreateSession(agent, cwd)`, применить `-model/-effort/-permission-mode` новыми методами Manager; вернуть `{sessionId: <domain.SessionID>}`. |
| `session/load {sessionId, cwd, mcpServers?}` | Найти сессию `Manager.GetSession`; сверить канонический `cwd` с `snapshot.Cwd` (ошибка `-32602` при несовпадении/отсутствии папки); `mcpServers` непустой — отклонить; проиграть историю из `EventLog.History(id, 0)` как `session/update` (см. маппинг ниже) до ответа `{}`; runtime не запускать — он поднимется лениво при первом `session/prompt` (resume по `NativeID`). |
| `session/prompt {sessionId, prompt:[...]}` | Принимать только текстовые content blocks (`text`), склеивать их в один текст (с `\n` между блоками); `image`/`audio`/`resource`/`resource_link` → `-32602` `unsupported_content`. Проверить, что для сессии нет активного ACP-prompt. `Manager.SendMessage(ctx, id, text)`; ждать итог хода/запросы, отправляя `session/update` и `session/request_permission`; вернуть `{stopReason}` (`end_turn` / `cancelled`; `max_tokens` только если появится достоверный признак в `TurnResult`). Ошибки Manager → JSON-RPC error с маппингом. |
| `session/cancel` (notification) | `Manager.Interrupt(ctx, sessionId)` (игнорировать `ErrNoRuntime`/неизвестную сессию); активный prompt завершается `stopReason: cancelled`; висящий `session/request_permission` для этого хода закрывается как cancelled/deny, поздний ответ клиента игнорируется. |
| Неизвестный метод | `-32601`. Некорректные параметры/неизвестные поля — `-32602`. |

**Маппинг go-chamber → ACP**:

| go-chamber | ACP |
|---|---|
| `SessionID` | `sessionId` (стабильный, переживает рестарт; `session/load` по нему) |
| `ItemAssistantMessage` / `EventTextDelta` | `session/update` → `agent_message_chunk` (`messageId` = ItemID). Для стрима: `EventTextDelta` отдаём чанками; финальный `item.updated` отдаём как чанк, только если для этого item не было дельт (чтобы не дублировать текст) |
| `ItemReasoning` | `session/update` → `agent_thought_chunk` |
| `ItemToolCall`, `ItemCommand` | `tool_call` (`status: in_progress`, `toolCallId`, `title`/`rawInput`) при pending/streaming → `tool_call_update` (`completed`/`failed`, `content` с результатом/командой и exit code); `kind`: command/bash → `execute`, read/ls/find/grep → `read`/`search`, edit/write → `edit`, прочее → `other` |
| `ItemFileChange` | `tool_call_update`/`tool_call` с `kind: edit` и diff-контентом (`path`+`diff`) |
| `ItemPlan` | `session/update` → `plan` (если удаётся разобрать пункты; иначе не отправлять/текстом) |
| `ItemUserMessage` (в `session/load`) | `session/update` → `user_message_chunk` |
| `RequestPermission` | server→client запрос `session/request_permission`: `toolCall` из `Request.ItemID`/`Gist()`/`Payload`, опции `allow_once` (Allow:true), `allow_always` (Allow:true, AllowForSession:true), `reject_once` (Allow:false). Ответ `selected.optionId` → `RequestAnswer`; `cancelled`/неизвестная опция/ошибка → отказ (fail-closed). |
| `RequestQuestion`, `RequestElicitation` | В стандартном ACP v1 нет структурированного вопроса/elicitation: v1 отвечает отказом с пояснением (`Allow:false`, message «ACP does not support user questions/elicitation»), чтобы ход не завис; запись `decision` остаётся в транскрипте. Расширение — открытый вопрос. |
| `TurnResult` | `stopReason`: `Stopped` или непустой `InterruptionReason` → `cancelled`; иначе `end_turn`. Ошибка турна остаётся в событиях/логе и stderr; при необходимости можно вернуть JSON-RPC error вместо ответа (решить тестом/контрактом). |

**Права и безопасность ACP**: новые сессии получают только `-permission-mode`
процесса (ACP-клиент не может сам запросить `bypassPermissions`/`full-access`);
`session/new`/`load` не принимают permission mode; загруженная сессия сохраняет
сохранённый режим. Permission-запрос никогда не удовлетворяется автоматически:
только явный выбор клиента; неизвестный/битый ответ = отказ. Вопросы/elicitation
не превращаются в allow. `loadSession` проверяет `cwd`; ссылки на папки вне
сессии не открываются.

**Чего ACP не умеет в v1** (честно отражается в capabilities/ошибках):
`mcpServers` per-session, image/audio/embedded/resource content, client fs/terminal
методы, modes/commands/plans как редактируемые ACP-сущности, `session/list`,
`session/resume`, `session/close`, `session/set_config_option` (смена модели/effort
через ACP), структурированные вопросы/elicitation, ожидание фоновых субагентов
после `turn.ended`.

### 3. SDK / JSON-RPC API (`go-chamber rpc` и опционально `POST /api/rpc`)

**Назначение**: стабильный версионированный программный контракт поверх
`Manager`/событий go-chamber. Не заменяет MCP и не дублирует REST UI.

**Транспорт v1 (основной)**: `go-chamber rpc [общие runtime-флаги]` — NDJSON
JSON-RPC 2.0 по stdio, stdout только кадры, логи в stderr. Один процесс = один
клиент (обычно родительский скрипт/приложение), owner-доступ, lock data-dir,
без токена и без сетевого порта. `shutdown {}` отвечает, закрывает `Manager` и
завершает процесс с кодом 0; EOF делает то же; сигналы — `Interrupt` активных
ходов + `core.Close()`.

**Версионирование**:

- `initialize` обязателен первым запросом; параметр `protocolVersion` — целое
  `1`; несовпадение → `-32602` с `data.code: "unsupported_protocol_version"` и
  `supported: [1]`. До `initialize` остальные методы → ошибка
  `data.code: "not_initialized"`.
- В пределах major-версии новые методы и необязательные поля добавляются
  аддитивно; существующие поля/семантика не ломаются. Сервер отклоняет
  неизвестные поля в параметрах запросов (как принято в проекте, чтобы ловить
  опечатки), клиенты обязаны игнорировать неизвестные поля в ответах/событиях.
  Ломающее изменение → `protocolVersion: 2`.
- `initialize` возвращает `{protocolVersion: 1, serverInfo:{name:"go-chamber",
  version:<hash бинарника>}, capabilities:{sessions:true, streaming:true,
  wait:true, images:false}}`; версия бинарника уже вычисляется
  `executableVersion()` в `cmd/go-chamber`.

**Методы** (params — объект; результат — объект; ошибки — JSON-RPC error):

| Метод | Параметры → результат | Реализация |
|---|---|---|
| `initialize` | `{protocolVersion, clientInfo?}` → `{protocolVersion, serverInfo, capabilities}` | проверка версии, запоминание capability клиента |
| `session.create` | `{agent, cwd, model?, effort?, permissionMode?, approvalReviewer?}` → `{session: SessionSnapshot}` | валидировать `domain.AcceptsPermissionMode`/`ValidateModelChoice` до создания; `Manager.CreateSession` + `SetModel`/`SetPermissionMode`/`SetApprovalReviewer`; `preset` (PLAN1) — аддитивно позже |
| `session.list` | `{includeArchived?, cwd?}` → `{sessions: [...]}` | `Manager.ListSessions`, фильтры как в MCP |
| `session.get` | `{sessionId}` → `{session}` | `Manager.GetSession` |
| `session.send` | `{sessionId, text}` → `{seq}` | `Manager.SendMessage` (новый ход; busy → ошибка `session_busy`); `seq` — `events.LastSeq(id)` после записи user item; только непустой текст |
| `session.steer` | `{sessionId, text}` → `{seq}` | `Manager.Steer` (дописать в активный ход или начать новый) |
| `session.interrupt` | `{sessionId}` → `{}` | `Manager.Interrupt`; `ErrNoRuntime` — успех (как MCP/HTTP) |
| `session.events` | `{sessionId, sinceSeq?, maxEvents?}` → `{events: [domain.Event], nextSeq, hasMore}` | `hub.History(id, since)`, ограничение `maxEvents` (по умолчанию 200, максимум 1000), `nextSeq` — `Seq` последнего отданного события или `sinceSeq`; страница не режет события пополам (следующий запрос с `nextSeq`) |
| `session.subscribe` | `{sessionId, sinceSeq?}` → `{seq}` | Подписка на `session.event` notifications. Если `sinceSeq` задан — сначала отправить уведомления `session.event` для истории `Seq > sinceSeq`, затем ответ `{seq: lastDelivered}`; если не задан — без replay, `seq = events.LastSeq(id)`. Затем live-события с `Seq > seq` по порядку. Повторный subscribe заменяет подписку. При `hub.Lagged()` — уведомление `session.lagged {sessionId, lastSeq}`; клиент перечитывает `session.events` и переподписывается. |
| `turn.wait` | `{sessionId, sinceSeq?, timeoutMs?}` → `{status, seq, final?, error?, requests?, activity?}` | общий `sessionwait` (та же семантика, что MCP `wait`: `idle`/`running`/`needs_answer`/`interrupted`/`detached`, default 120 с, cap 30 мин, recheck 5 с); `final` из `domain.Transcript.Final`, `activity` из `Activity` |
| `request.list` | `{sessionId?}` → `{requests: [domain.Request]}` | `Manager.PendingRequests`, фильтр по сессии |
| `request.respond` | `{sessionId, requestId, allow, message?, allowForSession?, answers?, content?}` → `{}` | `Manager.RespondRequest` с `app.RequestAnswer`; неизвестный/уже отвеченный → `request_not_found` |
| `shutdown` | `{}` → `{}` | остановить приём, закрыть `core`, выйти 0 (только stdio; на HTTP — ошибка `unsupported`) |

**Уведомления server→client** (только stdio v1; на HTTP поток идёт через `/api/ws`):

- `session.event {sessionId, event: domain.Event}` — для подписанных сессий; содержит
  все нормализованные события, включая `request.opened`/`request.resolved`,
  `item.updated`, `turn.started`/`turn.ended`. Клиент отвечает на запросы методом
  `request.respond` (не server→client request; это проще и не требует двусторонних
  запросов в JSON-RPC peer, в отличие от ACP permission).
- `session.lagged {sessionId, lastSeq}` — подписчик не успел; клиент синхронизируется
  через `session.events`/повторный `session.subscribe`.
- Порядок записи кадров строго последовательный (один writer/очередь на
  соединение), чтобы уведомления и ответы не перемешивались; при переполнении
  очереди подписчика — `session.lagged`, а не блокировка `hub.Publish`.

**Ошибки**:

- Стандартные JSON-RPC: `-32700` parse error (битая строка — игнорировать/
  ответить, если возможно), `-32600` invalid request, `-32601` method not found,
  `-32602` invalid params (включая неизвестные поля, неверную версию,
  неверный `sessionId`-формат), `-32603` internal.
- Прикладные: `code: -32000`, `message` — человекочитаемое, `data: {code}`
  стабильные машинные коды: `session_not_found`, `request_not_found`,
  `session_busy`, `invalid_permission_mode`, `invalid_model`, `invalid_agent`,
  `cli_missing`, `folder_gone`, `folder_not_found`, `not_initialized`,
  `unsupported`, `unsupported_protocol_version`, `internal`. Маппинг — по
  `errors.Is` на ошибки `app`/`domain` (см. `http.fail` как образец).
- На HTTP транспорте ошибки аутентификации (`401`/`403`) и лимит размера тела
  (`1 MiB`, как `decode`) приходят до/вместо JSON-RPC.

**Аутентификация и удалённый доступ**:

- **Локально (stdio)**: доверие ОС-пользователю, lock data-dir, без токена/сети.
  Это рекомендуемый способ встраивания; токен не нужен и не печатается.
- **Удалённо / к работающему серверу (опциональный этап)**: создать диспатчер
  `sdk.Server` один раз и смонтировать в существующем `httpapi.Config` как
  `RPC http.Handler` на `POST /api/rpc` (single JSON-RPC request/response, без
  batch; тело ограничено 1 MiB). Он автоматически проходит через существующий
  `auth` middleware: `Authorization: Bearer <token>` или cookie после логина;
  `sameOrigin` для браузерных POST сохраняется; OAuth-токены по-прежнему
  открывают только `/api/mcp` (не расширяем их права на `/api/rpc`). На HTTP
  доступны только unary-методы (`session.*`, `turn.wait`, `request.*`,
  `session.events`); `session.subscribe` → `unsupported` (используйте
  `/api/ws` с теми же cookie/Bearer: он отдаёт `domain.Event` в JSON, а также
  служебные `server.version`/`presence`, которые SDK-клиент игнорирует);
  `shutdown` на HTTP запрещён (`unsupported`). Это даёт доступ к живым сессиям
  web-сервера без второго data-dir lock и без нового порта/схемы auth.
  `initialize` и версионирование те же; документация явно говорит, что HTTP —
  convenience-транспорт поверх `/api/ws`, а stdio — основной контракт.

**Документация и генерация**:

- `docs/sdk.md`: версия протокола, таблица методов/уведомлений/ошибок, примеры
  stdio-сессии, HTTP `/api/rpc` + `/api/ws`, правила версионирования, безопасность.
- `docs/cli.md` (headless), `docs/acp.md` (ACP и таблица маппинга/ограничений).
- Golden-фикстуры в `internal/adapters/sdk/testdata` и `internal/adapters/acp/
  testdata` для представительных кадров (initialize, create/prompt, event,
  permission, update, ошибки); тест сверяет JSON-теги/поля. Отдельный внешний
  Go-модуль SDK не создаём (PLAN1); генератор клиентов в v1 не добавляем —
  схема и golden-тест достаточны для ручных клиентов. Если понадобится
  автогенерация, её можно сделать позже из тех же Go-типов/схемы без изменения
  протокола.

### Переиспользование MCP и HTTP (без дублирования)

- **MCP не трогаем по смыслу**: его инструменты, HTTP-эндпоинт, OAuth и флаги
  безопасности остаются как есть. ACP/SDK/headless не реализуют MCP-протокол и
  не добавляют дублирующие tool-обёртки. Общее с MCP берём только на уровне
  кода: `domain.Transcript` (fold/рендер) и `sessionwait` (ожидание хода);
  MCP-адаптер переводится на них, его тесты должны остаться зелёными.
- **HTTP REST/WS не дублируем**: не создаём второй REST API сессий; SDK-диспатчер
  работает поверх `Manager` напрямую в stdio и может быть смонтирован одной
  строкой в существующий HTTP-сервер для удалённого доступа; поток событий там
  переиспользует `/api/ws`. UI-контракты (`/api/sessions*`, `/api/ws`,
  `/api/mcp`) не меняются.
- **Один `Manager`**: все поверхности — тонкие адаптеры; бизнес-логика (валидация
  режимов, busy-ходы, разрешения, события, persist, restore) уже в `app/domain`.

## Этапы реализации

Каждый этап начинается с падающих тестов и заканчивается зелёными целевыми
тестами; существующие web/MCP-тесты не должны деградировать.

### Этап 1. Общие строительные блоки и composition core

- Вынести `domain/transcript.go` из `internal/adapters/mcp/transcript.go`
  (`Fold`, `Final`, `Activity`, `Render`, `Line`), перевести MCP на него.
- Создать `internal/adapters/sessionwait` с общим `Check`/`Wait` (перенести
  логику `mcp/wait.go` и тесты); MCP использует его, сохраняя progress
  notifications.
- Создать `internal/adapters/jsonrpc`: NDJSON framing, произвольная длина строк,
  запросы/ответы/уведомления, таймауты/отмена, конкурентная обработка.
- Разделить `cmd/go-chamber`: `flags.go`, `core.go`, `server.go`, `main.go`;
  диспетчер подкоманд `serve` (по умолчанию)/`run`/`acp`/`rpc`; общие коды
  выхода и обработка сигналов; `serve` сохраняет текущие флаги/вывод/тесты
  `run(ctx,args,out)`.
- Готово, когда: `go test -race ./internal/domain ./internal/adapters/mcp
  ./internal/adapters/jsonrpc ./internal/adapters/sessionwait ./cmd/go-chamber`
  зелёный; существующие `cmd`-тесты работают без изменений поведения;
  `go-chamber -nope` по-прежнему ошибка; `make go-cover` проходит пороги
  покрытия для затронутых пакетов.

### Этап 2. Headless CLI (`go-chamber run`)

- `internal/adapters/headless` + `cmd/go-chamber/headless.go`.
- Флаги/валидация, stdin-промпт с лимитом, create/resume сессии, `-model/
  -effort/-permission-mode`, output `text|json|stream`, wait, `-request-policy`,
  `-timeout`, сигналы, коды выхода, отсутствие listener/token, понятная ошибка
  lock.
- Тесты: unit-раннер с фейковым `Sessions`/`hub`; cmd-тесты `run` с реальным
  `Manager`/fake runtime; e2e с `fakeclaude`/`fakecodex` и fake OpenAI-провайдером
  для Native (проверка native path).
- Готово, когда: text/json/stream работают с Claude, Codex и Native (fake
  provider); resume продолжает сохранённую сессию; `-output json`/`stream`
  детерминированно парсятся; коды 0/1/2/3/4/5/6 покрыты; сигнал прерывает ход и
  не оставляет дочерних процессов; отсутствие HTTP-порта и токена проверено;
  `docs/cli.md` написан.

### Этап 3. ACP-сервер

- `internal/adapters/acp` + `cmd/go-chamber/acp.go`.
- Транспорт через `jsonrpc`; `initialize`, `authenticate`, `session/new`,
  `session/load` (replay), `session/prompt`, `session/cancel`,
  `session/request_permission`, `session/update`; маппинг item/request/result;
  per-session сериализация, один prompt на сессию, fail-closed permission,
  отмена при cancel/EOF/signal.
- Тесты: in-memory pipe с фейковым Manager/hub; golden-кадры; e2e-клиент на
  Playwright/Go, запускающий бинарник с fake CLI и проверяющий поток, permission
  allow/deny/cancel, load/replay, stdout purity.
- Готово, когда: ACP-сценарии редактора/автоматизации проходят; неподдерживаемые
  возможности дают явные ошибки; `session/load` сверяет `cwd`; stdout парсится
  как чистый JSON-RPC даже при логах; `docs/acp.md` написан; web/MCP не затронуты.

### Этап 4. SDK JSON-RPC (stdio)

- `internal/adapters/sdk` + `cmd/go-chamber/rpc.go`: протокол `initialize`
  v1, методы `session.*`, `turn.wait`, `request.*`, `shutdown`, уведомления
  `session.event`/`session.lagged`, версионирование, коды ошибок, подписки с
  replay/lag, последовательный writer.
- Тесты: unit-протокола с фейковым `Sessions`/`hub` (валидация, маппинг ошибок,
  subscribe/lag, параллельные запросы, shutdown во время wait), golden-фикстуры,
  e2e с fake CLI + Native fake provider; проверка persistence (после выхода
  сессия видна web-серверу, запущенному на том же data-dir).
- Готово, когда: stdio-сессия проходит полный цикл create/send/subscribe/wait/
  respond/interrupt/shutdown; ошибки/версии соответствуют таблице; stdout
  содержит только JSON-RPC; `docs/sdk.md` и golden-тесты на месте.

### Этап 5 (дополнительно, после стабилизации stdio). HTTP `/api/rpc`

- Смонтировать тот же `sdk.Server` (unary) в `httpapi.Config`/`server.go` через
  существующий `auth`; запретить `shutdown`/`subscribe` на HTTP; описать `/api/ws`
  как поток событий; тесты auth (Bearer/cookie/401/403/same-origin/OAuth
  отклоняется на `/api/rpc`, но работает на `/api/mcp`), e2e работы с живым
  web-сервером и существующими сессиями.
- Готово, когда: удалённый клиент с мастер-токеном вызывает SDK-методы на
  запущенном сервере, видит события через `/api/ws`, не ломает UI/MCP; OAuth
  права не расширены.

### Этап 6. Документация, наблюдаемость, финальная проверка

- Сводка в `docs/*.md`, ссылки из `AGENTS.md`/`docs/native-runtime.md` при
  необходимости (только документация; код не трогаем на этапе планирования).
- Проверка `make check` (линтеры, покрытие, `tsc -b`), полный e2e (`make e2e`),
  ручной smoke с реальными `claude`/`codex` по `docs/smoke.md` дополняется
  headless/ACP/SDK-сценариями по желанию.

## TDD-план

### Unit / component

- **domain.Transcript** (`internal/domain/transcript_test.go`): перенос и
  расширение тестов из `mcp/server_test.go` (fold, `final`, `activity`,
  `render` с обрезкой по UTF-8, неизвестные типы, дельты без item, порядок).
- **jsonrpc** (`internal/adapters/jsonrpc`): склеивание/разделение строк,
  очень длинные строки без `bufio.Scanner`-лимита, пустые/битые строки,
  корреляция id, ошибки parse/invalid/not found, уведомления, server→client
  запросы и ответы, отмена контекста, конкурентные запросы и один writer,
  race-тест, закрытие pipe.
- **sessionwait** (`internal/adapters/sessionwait`): адаптированные тесты
  `mcp` wait (`since_seq`, `needs_answer` один раз/на таймауте, recheck, cap,
  lag/закрытие, `Close` будит блокировку).
- **headless** (`internal/adapters/headless`): маппинг флагов/валидация,
  stdin-лимит, create/resume/agent/cwd/model/mode, text/json/stream, policy
  `fail`/`deny`, timeout, interrupt/сигнал, коды выхода, lag-resync,
  session id в stderr/JSON.
- **acp** (`internal/adapters/acp`): initialize capabilities/версия;
  new/load (cwd mismatch, mcpServers, replay); prompt text concat/unsupported
  blocks/busy; маппинг всех item-видов и TurnResult; permission allow/deny/
  allow_for_session/cancel/unknown option/ошибка клиента (fail-closed);
  question/elicitation отказ; cancel и EOF во время хода/permission;
  несколько сессий; порядок update-уведомлений; race-тест.
- **sdk** (`internal/adapters/sdk`): initialize/version/not_initialized;
  все методы и их валидация (неизвестные поля, пустой текст, bad agent/mode);
  маппинг ошибок `app/domain` → JSON-RPC; subscribe replay/live/lag/dedupe;
  порядок уведомлений и ответа; `turn.wait`; shutdown/EOF; параллельные
  запросы; race-тест.
- **cmd/go-chamber**: диспетчер подкоманд vs старые флаги; usage/exit codes;
  lock-конфликт между serve/run/acp/rpc; отсутствие token/порта у не-serve;
  сигналы; `core.Close` без утечек (fake runtime фиксирует Close).
- **http/rpc** (этап 5, если делаем): маршрут отсутствует без `Config.RPC`;
  Bearer/cookie/401/403/same-origin; OAuth-токен на `/api/rpc` отклонён; тело
  >1 MiB отклонено; batch/`shutdown`/`subscribe` отклонены.

### Contract / integration (реальный Manager + фейковый runtime)

- Общие контрактные тесты поверх `app.Manager` с `hub.NewLogged` и in-memory
  `SessionRepo`/`EventLog` (или SQLite в temp): полный цикл create → send →
  permission/question → respond → turn end; проверка, что ACP/SDK/headless
  видят одинаковые `domain.Event` и корректно переживают `Restore`.
- Проверка, что `mcpapi` после перехода на `domain.Transcript`/`sessionwait`
  проходит все существующие тесты без изменения поведения (включая progress).
- Golden-тесты: ACP initialize/update/permission/prompt response; SDK
  initialize/result/notification/error; headless json/stream output; сверка
  с `testdata/*.json`.

### E2E с фейковыми CLI и fake provider

- Playwright (как `e2e/tests/mcp.spec.ts`) или отдельные Go-интеграционные
  тесты, запускающие собранный бинарник с `PATH` на `bin/fakes`:
  - `cli-headless.spec.ts`: `run` с `fakeclaude`/`fakecodex` (echo, permission,
    question, crash) и Native через `e2e/fixtures/native-provider.mjs`
    (`OPENROUTER_API_KEY=e2e-native`, `-native-openrouter-url`): text/json/
    stream, resume, `-request-policy=deny|fail`, timeout, SIGINT, lock занят
    другим процессом, `token` не создан, порт не открыт.
  - `acp.spec.ts`: запуск `go-chamber acp` с fake CLI; NDJSON-клиент выполняет
    initialize → session/new → prompt (стрим updates) → permission allow/deny →
    cancel → load; проверяет, что stdout — только JSON-RPC, а process exit
    корректен.
  - `sdk.spec.ts`: запуск `go-chamber rpc` с fake CLI/Native fake provider;
    initialize → create → subscribe → send → wait → permission respond →
    interrupt → shutdown; затем запуск web-сервера на том же temp data-dir и
    проверка, что сессия и история на месте. Для этапа 5 — HTTP `/api/rpc` к
    `webServer` Playwright и события через `/api/ws`.
- Тесты не должны занимать фиксированные порты web-e2e (использовать temp
  data-dir и `-addr 127.0.0.1:0` только там, где нужен сервер); убирать
  дочерние процессы в `finally`/`t.Cleanup`.

### Отсутствие регрессий

- Все существующие `cmd/go-chamber`, `internal/adapters/mcp`, `internal/app`,
  `internal/adapters/http` тесты остаются зелёными; MCP-поведение и JSON-контракты
  не меняются.
- `make check` (lint, `go test -race`, покрытие ≥ порогов, `tsc -b`) и
  `make e2e`; `scripts/coverage-gate` для новых пакетов адаптеров ≥80%.
- Проверка, что обычный `go-chamber -addr ... -data ...` стартует и печатает
  тот же startup URL/токен, что раньше.

## Риски и обратная совместимость

- **Двойной запуск и lock**: `run`/`acp`/`rpc` и `serve` используют один
  exclusive `<data>/lock`; второй процесс падает до открытия SQLite и не портит
  seq/tmux/статусы сессий. Обратная сторона: нельзя одновременно держать
  web-сервер и ACP/headless на одном data-dir — документировать, давать понятную
  ошибку; для SDK с работающим сервером предусмотрен `/api/rpc` (этап 5) или
  отдельный `-data`. Не снимать lock для stdio ради удобства.
- **SQLite/seq**: без lock два процесса могли бы столкнуться `LastSeq`/`seq` и
  пометить чужие сессии interrupted; lock обязателен и тестируется. Внутри одного
  процесса `/api/rpc` делит `Manager`/`hub` с UI — отдельной БД нет.
- **Permission bypass**: локальный stdio — owner-доступ, но запросы не
  авто-allow: headless default `fail`, `deny` только явный; ACP
  `session/request_permission` fail-closed (неизвестный ответ/обрыв = отказ),
  вопросы/elicitation не превращаются в allow; ACP-клиент не выбирает
  permission mode; SDK `request.respond` требует явного `allow`; удалённый HTTP
  `/api/rpc` использует мастер-токен (не OAuth), не расширяя права OAuth-клиентов;
  TLS-предупреждение и `sameOrigin` сохраняются. Риск: владелец сам запускает
  `--permission-mode bypassPermissions`/`full-access` — это явное действие,
  документируется.
- **Утечки процессов**: Ctrl+C/EOF/SIGTERM/timeout должны прерывать ходы и
  закрывать runtime/фабрики в пределах короткого grace-периода; иначе CLI-агенты
  останутся сиротами. Тесты с fake CLI, который держит дочерний процесс
  (`FAKECLAUDE_CHILD_PIDFILE`), и с сигналами/EOF.
- **Загрязнение stdout**: любая библиотека/логгер/фабрика, пишущая в stdout,
  ломает ACP/SDK/`--output stream`. Все `Logf`/предупреждения/ошибки — только
  stderr; тесты парсят весь stdout как NDJSON/JSON без исключений.
- **Обрыв/гонки**: конкурентные запросы JSON-RPC, permission-ответ после cancel,
  подписка во время replay, закрытие pipe во время wait, lag подписчика.
  Закрывается конкурентной обработкой, очередями, `session.lagged`,
  мьютексами writer и race-тестами.
- **Фоновые задачи/субагенты**: `turn.ended` корневого хода может прийти раньше
  завершения фоновых субагентов/задач (`manager` живёт дальше, `background.work`/
  `subagent.spawned` в событиях). v1 всех поверхностей повторяет семантику MCP
  `wait` (ждёт окончания текущего хода, не фоновых детей); документировать и
  решить в открытых вопросах (возможно, ждать `BackgroundTasks==0` по флагу).
- **Restore и авто-таймеры**: `Manager.Restore` в не-serve режимах может
  взводить `autoContinue`/idle-таймеры для чужих сессий (квотное автопродолжение).
  Нужно либо не взводить auto-continue в `run`/`acp`/`rpc` (небольшая опция
  `ManagerConfig`), либо явно документировать; тест на отсутствие неожиданного
  старта ходов в headless.
- **Обратная совместимость CLI**: аргументы, начинающиеся с `-`, и отсутствие
  аргументов должны вести себя как раньше (`serve`); добавлять подкоманды только
  как первый аргумент-слово; `run(ctx,args,out)` и текущие тесты сохранить.
  Флаги с `--`/`-` принимает стандартный `flag`; в справке явно указать оба
  варианта.
- **Обратная совместимость API**: новые поля/маршруты только аддитивные; SDK
  версионируется `protocolVersion`, golden-тесты ловят случайные изменения
  JSON-тегов `domain.Event`; MCP/HTTP-контракты не меняются; OAuth не получает
  новых прав; существующие сессии/события читаются без миграций.
- **ACP-совместимость**: ACP-спецификация и клиенты различаются в поддержке
  `loadSession`, `session/request_permission` и content blocks; протокольные
  типы изолированы в адаптере, неподдерживаемое явно отклоняется/не заявляется в
  capabilities, golden/контрактные тесты обновляются вместе со спецификацией.
- **SDK-дрейф**: абстракция `domain.Event` как часть SDK-контракта означает, что
  изменения доменных событий надо сопровождать версией/golden; новые методы —
  только аддитивно; документация `docs/sdk.md` — обязательная часть Definition
  of Done.

## Открытые вопросы, зависимости, оценка сложности

### Открытые вопросы

1. **Совместная работа с web-сервером**: достаточно ли exclusive lock + отдельный
   `-data` для `run`/`acp`/`rpc`, или нужен проксирующий режим (headless/ACP
   через запущенный HTTP `/api/rpc` + `/api/ws`)? v1: exclusive lock; HTTP
   `/api/rpc` — только для SDK-клиентов/удалённых вызовов.
2. **Default/агент ACP и смена модели**: оставить только флаги процесса (`-agent
   native` по умолчанию) или добавить ACP `session/set_config_option` для
   model/effort из `Manager.Models`? В v1 — флаги процесса, расширение позже.
3. **Вопросы и elicitation в ACP**: auto-deny с записью в транскрипт (v1) или
   расширение `_goChamber/requestQuestion`/маппинг одиночного single-select
   вопроса в `session/request_permission`? Решить после первых реальных
   ACP-клиентов.
4. **Ожидание фоновых субагентов/задач**: должен ли `session/prompt`/`turn.wait`/
   headless ждать `BackgroundTasks == 0` и дочерние сессии PLAN5, или повторять
   текущий `turn.ended`-контракт MCP? Сейчас v1 — как MCP; можно добавить
   `waitForBackground` в SDK/ACP как аддитивную опцию.
5. **HTTP `/api/rpc`**: делать ли в этом плане (этап 5) или отложить до
   реального запроса; если делать — достаточно ли `/api/ws` для потока (без
   отдельного фильтра/курсора) или нужен `GET /api/rpc/events` SSE? Рекомендация:
   stdio первичен, HTTP-монтирование после него, `/api/ws` переиспользовать без
   нового протокола.
6. **Origin/Seen для новых поверхностей**: оставлять пустой owner-origin (v1) или
   вводить `OriginCLI`/`OriginACP`/`OriginSDK` для прозрачности транскрипта? Если
   появится удалённый SDK с отдельной авторизацией — обязательно свой origin и
   `DelegateMayDrive`.
7. **Изображения/вложения**: поддерживать ли их в SDK/ACP/headless (Native image
   references, `/api/sessions/{id}/images`) или оставить текстовые поверхности до
   PLAN8? v1 — текст; capabilities явно `images:false`.
8. **Клиенты/кодогенерация**: достаточно ли `docs/*.md` + golden-фикстур или
   нужен публикуемый Python/TS-клиент вне go-chamber? PLAN1 исключает отдельный
   публичный Go-модуль; v1 — документация и golden.
9. **Auto-continue в не-serve Restore**: отключать авто-продолжение квотных
   сессий в headless/ACP/SDK (рекомендуется) или сохранять поведение web?
10. **Именование/алиасы**: `run`/`acp`/`rpc` + опциональный `serve` — принять ли
    эти имена как стабильные; нужен ли `--json`/`-output` алиас или
    `--session-id`?

### Зависимости

- Внутри плана: этап 1 (core/transcript/sessionwait/jsonrpc) → этапы 2–4
  параллельно; этап 5 зависит от этапа 4 и существующего HTTP-адаптера.
- От других пунктов PLAN.md: жёстких нет. PLAN1 даёт `Extensions`/presets/
  `CommandRegistry` — SDK `session.create.preset`, команды в ACP/SDK и
  `docs/extensions.md` подключаются аддитивно после PLAN1; PLAN7 (версионируемый
  лог/экспорт) может переиспользовать `domain.Transcript` и повлиять на формат
  `session.events`; PLAN5 (субагенты/фоновые задачи) определяет семантику
  ожидания фоновых детей; PLAN4 (stdio LSP) может переиспользовать общий
  NDJSON/JSON-RPC транспорт (но LSP использует `Content-Length`, поэтому общий
  пакет стоит делать с явным framing-режимом или не связывать их).

### Оценка сложности

- Общая сложность: **L**.
- Этап 1 (core + transcript + sessionwait + jsonrpc): **M**.
- Headless CLI: **M** (много краевых случаев кодов/сигналов/stdin/потока).
- ACP-сервер: **L** (протокол, permission-мост, обновления, cancel/replay,
  совместимость).
- SDK stdio: **M/L** (версионирование, подписки, ошибки, golden).
- HTTP `/api/rpc` (опционально): **S/M** (тонкое переиспользование auth/WS).
- Основные риски трудоёмкости: корректность concurrent JSON-RPC/permission,
  stdout purity, коды/сигналы headless, совместимость ACP-клиентов и дисциплина
  обратной совместимости существующих web/MCP-контрактов.

## Краткое резюме

- PLAN6 добавляет три тонких адаптера к существующему `app.Manager`: headless CLI
  `go-chamber run`, ACP-сервер `go-chamber acp` и версионированный JSON-RPC SDK
  `go-chamber rpc`; опционально SDK монтируется на существующий HTTP `/api/rpc`
  под мастер-токеном и использует `/api/ws` для событий.
- Состояние и история остаются в SQLite/`hub`/`Manager`; общий composition core
  выносится из `cmd/go-chamber/main.go`, а fold/ожидание выносятся из MCP-адаптера
  в переиспользуемые `domain`/`sessionwait`, без изменения MCP- и HTTP-контрактов.
- Все stdio-режимы используют тот же exclusive lock data-dir, не создают токен и
  не слушают порт; stdout отдаётся только протоколу/выбранному формату, логи — в
  stderr. Permission-запросы никогда не разрешаются автоматически (headless
  `fail`/`deny`, ACP permission с fail-closed, SDK `request.respond`).
- Текущий вызов `go-chamber -addr ... -data ...` остаётся прежним; подкоманды —
  аддитивный первый аргумент. Новые пакеты: `domain/transcript.go`,
  `internal/adapters/{jsonrpc,sessionwait,headless,acp,sdk}` и HTTP-монтирование
  RPC; документация `docs/{cli,acp,sdk}.md`.
- Этапы: 1) общий core и блоки, 2) headless, 3) ACP, 4) SDK stdio, 5) опционально
  HTTP `/api/rpc`, 6) документация/проверки; всё по TDD с unit/race/golden и e2e
  на `fakeclaude`/`fakecodex`/`native-provider.mjs`.
- Главные риски: конфликт lock с работающим web-сервером (решается отдельным
  `-data` или HTTP `/api/rpc`), stdout purity, permission bypass, сироты при
  сигналах/EOF, семантика ожидания фоновых субагентов и обратная совместимость
  существующих сессий/API.
