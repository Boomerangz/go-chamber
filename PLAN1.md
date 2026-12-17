# PLAN1 — Расширяемость и композиция агентов

Связь с [PLAN.md](PLAN.md): пункт 1 макроплана, приоритет P0, зависимостей нет.
План опирается на текущий код go-chamber и сохраняет его архитектуру:
`domain → app → adapters`, один Go-бинарник, встроенный фронтенд, TDD и обязательные
e2e-сценарии для пользовательских возможностей.

## Цель и границы

Цель — дать go-chamber расширяемое ядро без вынесения логики из `domain`/`app`:

- единый in-process API инструментов (tool) и провайдеров инструментов;
- единый реестр команд (command) с обработчиками, а не только строкой для автодополнения;
- явный жизненный цикл хода / шага / инструмента и hook API для него;
- настраиваемая композиция возможностей Native-агента: agent presets (персоны,
  наборы инструментов, команды, command hooks), с хранением и UI.

### Что входит

- Контракты и реестры в `internal/app`: `ToolRegistry`, `HookRegistry`/раннер,
  `CommandRegistry`, сервис `AgentPresets`, общий фасад `Extensions`.
- Перевод существующих инструментов Native (`nativetools`, `taskTools`,
  `knowledgeTools`, `mcpclient.Dynamic`, `update_plan`, `ask_user`) на общий контракт
  и композицию через провайдеры/наборы инструментов без изменения их поведения
  по умолчанию.
- Хуки шагов и инструментов в `NativeRuntime`; общие turn-хуки для Native.
  Плюс адаптер command hooks (внешний процесс) с JSON-протоколом по stdin/stdout,
  настраиваемый в preset.
- Preset как данные: `id`, имя/описание, `agent: native`, персона/инструкции,
  tool sets + исключения инструментов, prompt-команды, command hooks.
- SQLite-миграции, HTTP API, настройки в web UI, выбор preset при создании
  Native-сессии и переключение preset у idle-сессии.
- Документ `docs/extensions.md` с контрактами, порядком хуков и протоколом
  command hooks.

### Что явно не входит

- Plugin marketplace, загрузка `.so`/плагинов, установка пакетов, каталог плагинов.
- Desktop, i18n, TTS/voice, IM-коннекторы, LiveShare, SSH, browser-use,
  computer-use, полноценный workspace-write sandbox, другие LLM-провайдеры в Native.
- Встраивание в циклы Claude Code / Codex / OpenCode, инъекция им system prompt,
  tool sets или hooks. У них остаются их собственные hooks/commands; go-chamber
  по-прежнему только отображает их hook-события как `ItemHook`.
- Модель/effort/permission mode/reviewer как поля preset. Это уже отдельные
  настройки сессии; смешение создало бы неоднозначный приоритет и риск
  неожиданного расширения прав. В v1 preset задаёт только композицию
  возможностей (инструкции, инструменты, команды, hooks).
- Пользовательские именованные tool sets, редактируемые через UI: в v1 наборы
  инструментов поставляются реестром (плюс готовые группы), а preset выбирает
  наборы и исключает конкретные инструменты.
- Мост «внешний процесс как tool»: для внешних инструментов уже есть MCP;
  in-process tool API предназначен для встроенных и будущих адаптеров.

## Текущее состояние по коду

Факты по прочитанному коду:

### Домен и порты

- `internal/domain/session.go`: `SessionSnapshot` и `Session` хранят `Model`,
  `Effort`, `PermissionMode`, `ApprovalReviewer`, но не имеют preset/persona/tool set.
- `internal/domain/item.go`: уже есть `ItemKind = ItemHook` и `HookOutcome`
  (`success`/`blocked`/`error`) — это отображение внешних хуков CLI, не наш hook API.
- `internal/domain/model.go`: `ModelTool`, `ModelToolCall`, `ModelRequest`,
  `ModelMessage`, `Conversation` — протокольно-нейтральные типы, удобная основа
  для tool API.
- `internal/app/ports.go`: `AgentRuntime` (`NativeID`, `Events`, `Send`, `Steer`,
  `Interrupt`, `StopTask`, `Respond`, `Close`) и `StartRequest` не содержат
  hook-ов или preset; `RuntimeFactory.Start` — единственная точка сборки runtime.
- `internal/app/complete.go`: `Command` — только данные (`Name`, `Description`,
  `ArgumentHint`, `Insert`), `CommandCatalog.Commands(ctx, agent, cwd)` не знает
  ни сессии, ни preset, ни обработчика; `Completer.Commands` просто проксирует каталог.

### Native: монолитный цикл и ad-hoc композиция инструментов

- `internal/app/native_runtime.go`:
  - порт `NativeTools` = `Definitions()`, `NeedsApproval(call)`, `Execute(ctx, call)`;
  - `NativeRuntimeConfig` содержит `Tools`, `PrepareTools`, `ReadOnlyShell`,
    `PermissionRule`, `OnTurnEnd` и др., но нет hook-ов/политики инструментов;
  - `runTurn` — цикл «модель → пакет tool calls → persist», с предварительной
    записью unknown outcome для каждого вызова до выполнения;
  - `definitions()` (строка 750) всегда добавляет `update_plan` и `ask_user` к
    `Tools.Definitions()`;
  - `execute` (строка 611) особо обрабатывает `update_plan`, `ask_user`, `bash`
    (вид item `command`, read-only shell, exit code), проверяет `PermissionRule`
    и сессионные `grants`; правило одобрения задаёт `Tools.NeedsApproval`;
  - `prepareTools` вызывается один раз перед циклом шагов (строки 414–430),
    изменённые имена инвалидируют `grants`.
- `internal/adapters/native/factory.go`:
  - `Factory.Tools func(StartRequest) (NativeTools, error)` — callback из `cmd`;
  - `Start` вручную оборачивает результат: `taskTools` (subagents, 4 активных,
    `canSpawnAgents` по `Parent`/`Depth`) поверх `knowledgeTools`
    (`project_knowledge`) поверх базовых/MCP tools;
  - optional-возможности определяются type assertion: `Prepare`, `ReadOnlyShell`,
    `io.Closer`, `DelegateNative` (через `NativeRuntime.cfg.Tools`);
  - системный prompt собирается конкатенацией фиксированной строки, workspace
    instructions/skills и подсказки про `update_plan`/`spawn_agent`;
  - `Commands` возвращает захардкоженные `compact`, `goal`, `handoff-review` плюс
    `SkillCommands(cwd)`; фильтр имён скиллов захардкожен в
    `nativetools/discovery.go` (`seen{"compact": true, "handoff-review": true}`).
- `internal/adapters/nativetools/tools.go`: конкретная структура `Tools` со всеми
  файловыми/шелл/discovery-инструментами; `NeedsApproval` захардкожен по имени
  (`read`/`ls`/`find`/`grep` — без одобрения); `Tools` знает `Cwd`, `ReadRoots`,
  `OutputDir`, `StandaloneChat`.
- `internal/adapters/mcpclient/dynamic.go` и `client.go`: `Dynamic` — единственный
  по-настоящему динамический источник (`Prepare` переподключает серверы, закрывает
  старые, возвращает изменённые имена; лимит 256 инструментов; имена
  `mcp_<server>_<tool>`; `NeedsApproval` всегда true для MCP).
- `internal/app/native_plan.go`: `planTool` и `updatePlan` — часть ядра runtime,
  а не реестра.
- `internal/adapters/hooks` не существует; `cmd/go-chamber` не регистрирует хуки.

### Внешние адаптеры

- Claude (`internal/adapters/claude`): запускается с `--include-hook-events`;
  `map.go` превращает `system/hook_started`/`hook_response` в `ItemHook`;
  `Commands` запускает короткий процесс с `disableAllHooks:true` и читает
  `commands` из `initialize`.
- Codex (`internal/adapters/codex`): `map.go` превращает `hook/started`/`hook/completed`
  в `ItemHook`; `Commands` — `skills/list` + `goal`.
- OpenCode (`internal/adapters/opencode`): `events.go`/`mapper.go`, `Commands` —
  `GET /api/command`.
- Ни один из них не отдаёт host-у управление инструментами/шагами, поэтому
  host-side hooks и tool sets применимы только к Native.

### Хранение, API, UI, тесты

- SQLite: миграции `internal/adapters/sqlite/migrations/0001…0052`;
  `sessionCols` в `store.go` — явный список колонок; `native_mcp_servers`
  (`0023`) хранит JSON-body с ключом `(project, name)` — готовый образец для
  репозитория preset; `native_runtime_settings` (`0051`) — singleton.
- Scoped-настройки: `NativeMCPSettings` (`internal/app/native_mcp.go`) и
  `NativePermissionRules` (`internal/app/native_permission_rules.go`) разрешают
  `personal`/`project` через `SessionRepo` + `projectRoot`; project-файл правил
  читается из `.agents/native-permissions.json`.
- HTTP: `internal/adapters/http/native_mcp.go`, `native_runtime_settings.go`,
  `sessions.go` (`POST /api/sessions` принимает `agent`, `cwd`, `model`, `effort`,
  `permissionMode`), `complete.go` (`GET /api/sessions/{id}/commands`).
- Web: `web/src/components/shell/settingsCatalog.ts` (категории и поиск),
  `NativeMCPSettings.tsx` / `NativeRuntimeSettings.tsx` (образец форм),
  `web/src/lib/api.ts` (`createSession(agent, cwd, choice)`).
- Тесты: `apptest`-контракты, `runtime_contract_test.go` у адаптеров,
  `cmd/go-chamber/native_test.go` (реальный HTTP + fake OpenAI-совместимый
  провайдер), Playwright с `testutil/fake*` для CLI и
  `e2e/fixtures/native-provider.mjs` для Native (фикстура видит `body.tools`
  и системные сообщения — можно проверять tool sets и персону).

Ключевые ограничения: всё новое сейчас требует правки `native_runtime.go`/
`factory.go`, набор доступных инструментов нельзя ограничить, шаги и вызовы
инструментов не имеют перехватчиков, команды не исполняются через реестр, а у
сессии нет persona/tool set.

## Предлагаемая архитектура

### Принцип API

- Go API расширений живёт в `internal/app` (экспортируемые типы и порты) и
  регистрируется в composition root `cmd/go-chamber` либо в адаптерах. Это
  контракт для PLAN2–PLAN6 и будущего SDK; отдельный внешний Go-модуль не
  создаём, чтобы не ломать слои и не плодить публичные зависимости.
- Наружу (без пересборки) расширение даёт:
  - существующий MCP (`internal/adapters/mcpclient`) — внешние инструменты;
  - command hooks в preset — внешние процессы-хуки по JSON-протоколу;
  - HTTP API preset-ов и команд.
- Никаких динамически загружаемых Go-плагинов.

### Пакеты и слои

| Где | Что появится |
|---|---|
| `internal/domain/agent_preset.go` | `AgentPreset`, `PresetID`, `PresetCommand`, `PresetHook`, `HookEvent`, валидация значений (без I/O) |
| `internal/domain/session.go` | `SessionSnapshot.Preset`, поле/методы `Session` для preset, наследование в fork |
| `internal/app/tool_registry.go` | `Tool`, `ToolSet`, `ToolProvider`, `ToolBinding`, `ToolRegistry`, выбор по preset, агрегат `NativeTools` |
| `internal/app/hooks.go` | события/решения хуков, `Hook`, `HookRunner`, порядок и обработка ошибок |
| `internal/app/command_registry.go` | `CommandRegistration`, `CommandHandler`, `CommandResult`, `CommandRegistry` |
| `internal/app/agent_presets.go` | сервис preset-ов: репозиторий, scope, встроенные preset-ы, резолв в профиль, валидация против реестров |
| `internal/app/extensions.go` | фасад `Extensions` с реестрами tools/hooks/commands/presets для передачи в `native.Factory` и `Completer` |
| `internal/app/native_runtime.go`, `native_*.go` | точки вызова hooks, фильтр core-инструментов, обработка команд; цикл не переписывается |
| `internal/adapters/native/*` | `taskTools`/`knowledgeTools` как `ToolProvider`; инструкции из preset; прокидывание emit/Close/capabilities |
| `internal/adapters/nativetools/*` | `Provider`/`Binding` для workspace-инструментов; новые инструменты в PLAN2 регистрируются так же |
| `internal/adapters/mcpclient/*` | `Dynamic` как `ToolProvider` с группой `mcp`; отключённый `mcp` не запускает соединения |
| `internal/adapters/hooks/command.go` | адаптер внешних command hooks (JSON stdin/stdout, timeout, bounded output) |
| `internal/adapters/sqlite/agent_presets.go` + миграции `0053`, `0054` | таблица `agent_presets`, колонка `sessions.preset_id` |
| `internal/adapters/http/agent_presets.go`, `sessions.go`, `complete.go` | REST preset-ов/tool sets, preset в create/switch сессии, команды с учётом preset |
| `web/src/...` | API-клиент, `AgentPresetsSettings.tsx`, выбор preset в new session/session details |
| `docs/extensions.md` | контракт расширений, порядок хуков, JSON-протокол command hooks |

### Tool API и tool sets

Рантайм по-прежнему видит простой `NativeTools` (это сохраняет стабильность
`NativeRuntime` и всех тестов). Реестр собирает его из провайдеров:

```go
// app/tool_registry.go
type Tool struct {
    Spec        domain.ModelTool
    Group       string // files | shell | plan | interaction | agents | knowledge | mcp
    NeedsApproval func(domain.ModelToolCall) bool
    Execute     func(ctx context.Context, call domain.ModelToolCall) (string, error)
}

type ToolSet struct {
    Name, Description string
    Groups []string // объединение групп
    Tools  []string // отдельные имена
}

type ToolProvider interface {
    Name() string
    Build(ctx context.Context, build ToolBuild) (ToolBinding, error)
}

type ToolBuild struct {
    Request      StartRequest
    Conversation ConversationMeta // ID, Parent, Depth, Background, ChatWorkspace
    Preset       domain.AgentPreset
    Emit         func(domain.Event) // late-bound runtime.Emit для taskTools
}

type ToolBinding interface {
    Tools() []Tool
    // optional, определяются type assertion:
    // Prepare(context.Context) (changed []string, err error) // MCP и др.
    // Close() error
    // ReadOnlyShell() NativeReadOnlyShell
    // DelegateNative(...) // для кнопки Delegate task
}
```

Правила:

- `ToolRegistry.RegisterProvider` / `RegisterToolSet` проверяют уникальность имён
  провайдеров, наборов и инструментов; дубликаты имён инструментов между
  провайдерами — ошибка сборки runtime с понятным сообщением.
- `Registry.Build(ctx, build, selection)` открывает провайдеры, объединяет
  инструменты, фильтрует по `selection` (`ToolSets`, `ExcludeTools`), возвращает
  `NativeTools`-агрегат. Агрегат:
  - отдаёт `Definitions()` только выбранных инструментов;
  - маршрутизирует `NeedsApproval`/`Execute` по имени и **отклоняет вызов
    выключенного/неизвестного инструмента** (как сейчас `unknown tool`), даже если
    модель его придумала;
  - агрегирует optional-возможности (`Prepare` по всем биндингам, объединяя
    changed; `Close` для всех; `ReadOnlyShell`; `DelegateNative`) — иначе
    ломаются инвалидация grants, уборка MCP-сессий, read-only shell и Delegate task;
  - при ошибке `Build` закрывает уже открытые биндинги.
- Если preset не выбран (`ToolSets` пуст), selection = встроенный набор `default`,
  который повторяет текущий набор инструментов один-в-один — обратная совместимость.
- Встроенные наборы регистрируются в коде:
  - `default` — все стандартные группы, включая `agents`, `knowledge`, `mcp`;
  - `read-only` — `files` (только чтение: `read`, `ls`, `find`, `grep`), `plan`,
    `interaction`, `knowledge` (запись в знания всё равно требует approval и
    блокируется в read-only режиме);
  - `coding` — файловые инструменты + `bash` + `plan`/`interaction`;
  - `orchestration` — `agents` (`spawn_agent`, `list_models`, `wait_agent`,
    `send_agent`, `stop_agent`);
  - `knowledge` — `project_knowledge`; `mcp` — все динамические MCP-инструменты.
  Группы/наборы служат только для выбора; владение/одобрение остаётся у самих
  инструментов.
- `update_plan` и `ask_user` пока остаются runtime-инструментами (им нужны
  `Emit`/`waitRequest`), но получают группы `plan`/`interaction` и участвуют в
  фильтре и hooks; в `NativeRuntimeConfig` передаётся `ToolPolicy` (какие
  runtime-инструменты разрешены). Их перенос в полноценный `ToolProvider` с
  `ToolHost` — возможное развитие, не обязательное для v1.
- Миграция существующих инструментов без переписывания логики: временный
  адаптер `LegacyBinding(app.NativeTools, groups, names)` превращает
  `Definitions/NeedsApproval/Execute` обёрток в `[]Tool`; для `mcpclient.Dynamic`
  сохраняются `Prepare`/`Close`/`ReadOnlyShell`. После миграции
  `Factory.Tools func(StartRequest) (NativeTools, error)` заменяется набором
  провайдеров в `cmd/go-chamber`; старый callback можно оставить как
  совместимость для тестов до конца этапа 2.
- `Factory.Start` больше не собирает `taskTools`/`knowledgeTools` вручную:
  провайдеры `workspace` (`nativetools`), `mcp` (`mcpclient`), `agents`
  (`native`), `knowledge` (`native`) регистрируются в composition root.
  Условия `canSpawnAgents` (Parent/Depth), `ChatWorkspace` и `ProjectKnowledge`
  остаются внутри провайдеров и используют `ToolBuild`.

### Hook API и жизненный цикл

События (строковые константы в `domain` для JSON preset-ов, типы событий/решений
в `app`):

- `turn.before` — перед началом работы модели над ходом (после разбора
  `/goal`, `/compact` и команд, до добавления сообщения пользователя в
  `Conversation.Messages` и до `persist`). Вход: текст/изображения, preset,
  сессия, cwd. Решение: `deny` с причиной (ход завершается без вызова модели,
  причина показывается notice-ом) либо продолжить; `Feedback`/`Instructions`
  не мутируют историю.
- `turn.after` — после того как результат хода записан в `Conversation` и
  `persist` прошёл, до публикации `EventTurnEnded`. Только наблюдение и
  побочные эффекты; изменить `TurnResult` нельзя.
- `step.before` — в начале каждой итерации цикла шагов, после
  steering/цели/компакта/`PrepareTools`, до `infer`. Вход: номер шага, модель,
  effort, список доступных инструментов, размер контекста. Решение: `deny`
  (ход завершается ошибкой/остановом без запроса) либо `Instructions` —
  дополнительный текст к `ModelRequest.Instructions` **только для этого
  запроса**, не сохраняется в истории.
- `step.after` — после успешного ответа модели и фиксации unknown outcome для
  tool calls, до выполнения инструментов. Только наблюдение (текст ответа,
  usage, имена вызовов); изменить уже закоммиченное сообщение нельзя.
- `tool.before` — после проверки, что инструмент существует и разрешён
  (`ToolPolicy`), до `PermissionRule`, approval и read-only проверок. Вход:
  `domain.ModelToolCall` (копия). Решение: `deny` с причиной (ход продолжается,
  модель получает ошибку инструмента с причиной, item помечается failed) или
  `Arguments` — замена аргументов (валидируется как JSON); изменения аргументов
  применяются к последующим хукам, permission-проверке, item и выполнению.
- `tool.after` — после выполнения инструмента, до записи результата в
  `Conversation.Messages[start+i]` и `persist`. Вход: call, output, ошибка/exit
  code. Решение: `Output` (замена текста, уходящего модели), `Feedback`
  (добавляется к выводу), нельзя изменить exit code/факт ошибки инструмента.
  Выполняется для всех вызовов, включая `ask_user` и `update_plan`.

Контракт хука — маленький интерфейс с необязательными колбэками на события:

```go
type Hook struct {
    Name  string
    Order int // меньше — раньше; при равенстве — порядок регистрации
    TurnBefore func(context.Context, TurnBeforeEvent) (TurnDecision, error)
    TurnAfter  func(context.Context, TurnAfterEvent)
    StepBefore func(context.Context, StepBeforeEvent) (StepDecision, error)
    StepAfter  func(context.Context, StepAfterEvent)
    ToolBefore func(context.Context, *ToolBeforeEvent) (ToolDecision, error)
    ToolAfter  func(context.Context, *ToolAfterEvent) (ToolResultDecision, error)
}
```

Порядок и семантика:

- Хуки вызываются синхронно на goroutine хода, по `Order`, затем по индексу
  регистрации; для одного события — детерминированно. Для `tool.before`
  решения применяются последовательно (rewrite args), первый `deny`
  короткозамыкает цепочку и отменяет остальные хуки этого события; для
  `tool.after` замены `Output`/`Feedback` применяются последовательно.
- `before`-хуки fail-closed: ошибка, паника, таймаут или отмена контекста
  `turn.before`/`step.before` завершают ход без запроса модели (или с ошибкой
  шага), `tool.before` превращается в ошибку инструмента (аналог отказа
  разрешения) и не выполняет инструмент. Паника перехватывается раннером.
- `after`-хуки не отменяют уже выполненное действие: ошибка/паника `turn.after`
  или `tool.after` пишется notice-ом/предупреждением в транскрипт, результат
  хода/инструмента остаётся. Отменённый контекст останавливает цепочку.
- Хуки **не могут обходить разрешения**: `tool.before` не может «разрешить»
  инструмент, пропустить `PermissionRule`, read-only режим или approval; он
  только запрещает/правит аргументы. Это отличает hooks от permission rules.
- Для командных hooks (из preset) действует timeout из конфигурации (по
  умолчанию 10 с, максимум 60 с) и лимит вывода 64 KiB; процесс запускается без
  shell, с cwd сессии, в отдельной группе процессов и убивается по таймауту
  вместе с детьми. Для in-process хуков действует контекст хода.
- `HookRunner` потокобезопасен: один экземпляр хука может вызываться из разных
  сессий concurrently, это фиксируется race-тестом и документацией.

Протокол command hooks (адаптер `internal/adapters/hooks`):

- Вход (stdin, один JSON): `event`, `sessionId`, `turnId`, `step`, `preset`,
  `cwd`; для `tool.*` — `tool` (`id`, `name`, `arguments`), для `tool.after` —
  `output`, `error`/`exitCode`; для `step.before` — `tools`, `model`, `effort`;
  для `turn.*` — `text`/`result`.
- Выход (stdout, JSON или пусто):
  - `tool.before`: `{"decision":"deny","reason":"..."}` или
    `{"arguments":{...}}`;
  - `tool.after`: `{"output":"...","feedback":"..."}`;
  - `step.before`: `{"instructions":"..."}` или `{"decision":"deny","reason":"..."}`;
  - `turn.before`: `{"decision":"deny","reason":"..."}`;
  - `turn.after`/`step.after`: stdout игнорируется.
- Ненулевой exit code, невалидный JSON, таймаут — ошибка хука (fail-closed для
  `before`, notice для `after`). Окружение наследуется как у локальных MCP
  серверов; секреты в preset не хранятся.

Точная последовательность в `NativeRuntime.runTurn` (существующие шаги
сохраняются):

1. Разбор `/goal`, `/compact`, разрешение исполняемой команды/вложений.
2. `turn.before` (если deny — notice и немедленный `TurnResult{Text: reason}`).
3. Добавление user-сообщения, `persist`.
4. Для каждого шага:
   - steering, goal budget, `persist`, чистка старых tool outputs, compaction;
   - `PrepareTools` (MCP) и инвалидация grants;
   - `step.before` (опциональный `Instructions` в запрос);
   - `infer` (стрим, события items) + `measure`, `persist`;
   - `step.after`;
   - если tool calls: для каждого вызова `tool.before` → `PermissionRule` →
     read-only/approval/grants → execute → `tool.after` → запись результата в
     `Conversation.Messages[start+i]` и `persist`; unknown outcome по-прежнему
     коммитится **до** выполнения;
   - если нет tool calls: goal/steering логика как сейчас.
5. `defer`: finish steering, пауза цели, `Busy=false`, `persist`.
6. `turn.after` (после `persist`, до `EventTurnEnded`; ошибки — notice).
7. `EventTurnEnded`, `OnTurnEnd`.

### Command API

- `Command` (JSON для UI) не меняется. Добавляется реестр с обработчиками:

```go
type CommandRegistration struct {
    Command // Name, Description, ArgumentHint, Insert
    Handler func(context.Context, CommandInput) (CommandResult, error)
}
type CommandInput struct {
    SessionID domain.SessionID
    TurnID    domain.TurnID
    Cwd       string
    PresetID  string
    Args      string // всё после имени команды
}
type CommandResult struct {
    Handled bool   // не вызывать модель
    Reply   string // notice в транскрипт, когда Handled
    Prompt  string // текст, заменяющий сообщение пользователя для модели
}
```

- `RegisterCommand` проверяет имя (`[a-z0-9_-]{1,32}`), уникальность и
  непустой обработчик; метаданные доступны через `Extensions.Commands()`.
- В Native итоговый список команд = встроенные (compact, goal, handoff-review)
  + скиллы из `SkillCommands` + зарегистрированные/`preset.Commands`.
  Зарезервированные имена (`compact`, `goal`, `handoff-review`) запрещены для
  preset-команд; при коллизии preset-команды со скиллом побеждает preset-команда
  (предупреждение в логе), дубликаты в реестре отклоняются при регистрации.
- Диспетчеризация в Native: сначала существующие `/goal` и `/compact`
  (сохраняют поведение и тесты), затем обработчик из реестра, иначе текст идёт
  модели как сейчас (так работают `/skill`). Ошибка обработчика показывается
  notice-ом и завершает ход без модели; `Prompt` подменяет текст запроса.
- Preset-команды — декларативные prompt-команды: `name`, `description`,
  `argumentHint`, `prompt`; `$ARGUMENTS` заменяется на аргументы (если
  плейсхолдера нет и аргументы непусты — дописываются через `\n\n`). Они
  конвертируются в `CommandRegistration` при сборке эффективного реестра для
  сессии.
- `Completer.Commands` (app) для Native дополнительно накладывает команды
  выбранного preset из `AgentPresets` + зарегистрированные метаданные, чтобы
  `/api/sessions/{id}/commands` и композер видели их без изменения сигнатуры
  `CommandCatalog`. Claude/Codex/OpenCode продолжают получать только свои
  команды.
- Обработчики команд исполняются в начале хода; steering (`absorb`) в v1
  обрабатывает только существующие `/goal` и обычный текст (как сейчас).

### Agent presets и персона

Данные (`domain`):

```go
type PresetID string

type PresetCommand struct {
    Name         string `json:"name"`
    Description  string `json:"description,omitempty"`
    ArgumentHint string `json:"argumentHint,omitempty"`
    Prompt       string `json:"prompt"`
}

type PresetHook struct {
    Name           string         `json:"name,omitempty"`
    Event          HookEvent      `json:"event"`
    Command        string         `json:"command"`
    Args           []string       `json:"args,omitempty"`
    TimeoutSeconds int            `json:"timeoutSeconds,omitempty"` // 1..60, default 10
}

type AgentPreset struct {
    ID           PresetID        `json:"id"`
    Name         string          `json:"name"`
    Description  string          `json:"description,omitempty"`
    Agent        AgentKind       `json:"agent"` // v1: только "native"
    Instructions string          `json:"instructions,omitempty"` // персона
    ToolSets     []string        `json:"toolSets,omitempty"`
    ExcludeTools []string        `json:"excludeTools,omitempty"`
    Commands     []PresetCommand `json:"commands,omitempty"`
    Hooks        []PresetHook    `json:"hooks,omitempty"`
}
```

- Валидация: `id` `[a-z0-9_-]{1,32}`; имя 1..80; `agent` только `native`;
  инструкции ≤ 32 KiB; `toolSets` существуют в `ToolRegistry.ToolSets()` (иначе
  ошибка сохранения); `excludeTools` — валидные имена `[a-zA-Z0-9_-]{1,64}`
  (динамические MCP-имена допускаются); команд ≤ 32, имён уникальны, не
  зарезервированы, `prompt` ≤ 16 KiB; hooks ≤ 16, события валидны, `command`
  непуст и без ведущих/хвостовых пробелов, `args` ≤ 32, timeout 1..60; общий
  размер конфигурации ограничен. Неизвестные поля при декодировании JSON
  отклоняются (как в `decode`/MCP).
- Scope и хранение: личные и проектные preset-ы в SQLite
  (`agent_presets(project, id, body)`; `project=""` — personal, иначе
  канонический корень репозитория, как в `NativeMCPRepo`), плюс встроенные
  preset-ы в коде. Приоритет при совпадении ID: project → personal → builtin;
  встроенные ID зарезервированы и не перезаписываются. Для резолва используется
  `SessionRepo` + `projectRoot` (worktree repo/chat workspace как в
  `NativePermissionRules`), а для формы новой сессии — `cwd`.
- Встроенные preset-ы: `default` (пустые инструкции, `ToolSets: ["default"]`,
  без hooks; эквивалент отсутствия preset) и `reviewer` (набор `read-only`,
  инструкция-персона «проверяй код и сообщай замечания, не меняя файлы», без
  hooks). Существующие сценарии Review не меняются — preset только появляется в
  выборе.
- Применение к сессии:
  - поле `SessionSnapshot.Preset string` (`json:"preset,omitempty"`), пустое
    значение = текущее поведение; SQLite-колонка `preset_id TEXT NOT NULL
    DEFAULT ''`;
  - создание Native-сессии принимает `preset` в `POST /api/sessions` (после
    валидации/резолва; ошибка неизвестного preset-а — 400, сессия не создаётся);
  - `Manager.SetPreset` (для Native): если runtime запущен и ход/фон не активны —
    runtime выводится (следующий `Start` соберёт новые instructions/tools/hooks);
    если ход или фон активны — помечается restart на следующий ход (тот же
    паттерн, что `SetPermissionMode`, но всегда `ErrRestartRequired` для
    Native); в ответе обновлённый snapshot;
  - fork наследует preset родителя; дочерние Native-сессии (subagent)
    наследуют preset родителя; у сессий без preset поведение не меняется;
  - если preset удалён или больше не валиден, `Start` возвращает понятную
    ошибку `ErrPresetNotFound`/`ErrInvalidPreset` (fail-closed, без отката к
    более мощному `default`), а UI предлагает выбрать другой preset;
  - резолв в `RuntimeProfile`: `Preset`, `Instructions`, `ToolSelection`,
    `Hooks` (in-process реестр + command hooks preset-а в порядке конфигурации),
    `Commands`. `StartRequest` получает поле `Preset domain.AgentPreset` (или
    `PresetID` + разрешение в Manager до `Runtime.Start`); `Factory` получает
    профиль и строит:
    - системный prompt: базовый текст → персона preset-а → workspace
      instructions/skills → подсказки (про plan/agent только если
      соответствующие инструменты включены);
    - tool selection в `ToolRegistry.Build`;
    - hooks preset-а в `HookRunner`.
- Персона не считается доверенной границей безопасности: она не может включить
  выключенные инструменты или обойти permission rules; `ToolPolicy` и
  `PermissionRule` применяются после неё.

### Совместимость с адаптерами

- **Native**: получает весь функционал; при пустом preset-е набор инструментов,
  инструкции, команды и разрешения совпадают с сегодняшними (проверяется
  golden/характеризующими тестами).
- **Claude / Codex / OpenCode**: `StartRequest.Preset` игнорируется фабриками
  (preset для не-Native отклоняется API); их команды и hook-события не
  меняются; никакие поля их протоколов не затрагиваются. Общие типы
  (`Command`, `SessionSnapshot` с `omitempty`) обратно совместимы.
- **MCP**: остаётся единственным внешним tool-протоколом; `mcp` провайдер
  подключается только если группа `mcp` выбрана (или preset не задан). Названия
  `mcp_<server>_<tool>`, лимит 256 и approval-политика сохраняются.
- **Клиентские контракты**: JSON `/api/sessions/{id}/commands` не меняется;
  snapshot получает необязательное поле `preset`; новые endpoints аддитивны.
- **Миграции**: `0053_agent_presets.sql` (таблица) и
  `0054_session_preset.sql` (`ALTER TABLE sessions ADD COLUMN preset_id TEXT
  NOT NULL DEFAULT ''`); старые сессии получают пустой preset; обновление
  `sessionCols`/`scanSession`/`Save` и тесты `migrations_test.go`.

### Конфигурация, API и UI

- HTTP:
  - `GET /api/native/tool-sets` — список наборов/групп/имён инструментов для
    формы preset (только метаданные, без секретов);
  - `GET /api/agent-presets?session=<id>` / `?cwd=<dir>` — `{project,
    presets: [{...AgentPreset, scope, builtIn}]}` (builtin + personal +
    project; для project нужен `session` или `cwd`);
  - `PUT /api/agent-presets/{scope}/{id}` (scope `personal`|`project`),
    `DELETE /api/agent-presets/{scope}/{id}`; ошибки валидации — 400
    (`ErrInvalidAgentPreset`), неизвестный scope/project — 400/404;
  - `POST /api/sessions` — необязательное `"preset": "<id>"`; ошибка
    неизвестного preset-а — 400 до создания сессии;
  - `POST /api/sessions/{id}/preset` — `{"preset":"<id>"}` для Native,
    возвращает snapshot; для не-Native — 400 `ErrPresetUnsupported`.
- Web:
  - `web/src/lib/api.ts`: типы `AgentPreset`, `ToolSetInfo`, функции списка/сохранения/
    удаления preset-ов, `preset` в `createSession` и `setSessionPreset`;
  - `Settings → Agents & models → Agent presets` (добавить пункт в
    `settingsCatalog.ts` и рендер в `SettingsPages.tsx`): список personal/project/
    builtin, форма создания/редактирования (id, name, description, instructions,
    tool set checkbox-ы, exclude tools, команды; hooks — минимальная форма или
    JSON-поле с валидацией; scope personal/project с подсказкой, что project
    требует открытой сессии/папки); встроенные — read-only;
  - диалог новой сессии: для Native — select preset-а (Default, если список
    пуст/не загружен — поведение как сейчас); выбор отправляется в
    `createSession`;
  - Session details для Native: показ выбранного preset-а и select для смены
    (`POST /api/sessions/{id}/preset`), с пояснением, что изменения применятся
    со следующего хода/после остановки текущего;
  - никаких CDN/новых зависимостей; стили и паттерны как у
    `NativeMCPSettings.tsx` / `NativeRuntimeSettings.tsx`.

## Этапы реализации

Каждый этап начинается с падающего теста (TDD), заканчивается зелёными
целевыми тестами и не ломает существующие.

### 1. Domain: preset и поле сессии

- Тесты `internal/domain/agent_preset_test.go`, дополнения `session_test.go`:
  валидация ID/имён/лимитов, JSON snapshot с `preset` и обратная
  совместимость, fork/restore, методы `SetPreset`/`Preset`.
- Добавить `domain.AgentPreset`, `PresetCommand`, `PresetHook`, `HookEvent`,
  `SessionSnapshot.Preset`, поле/методы `Session`, наследование в
  `NewForkSession` (только Native).
- Готово, когда: domain-тесты зелёные, `go test ./internal/domain` без I/O и
  внешних зависимостей, старые JSON-фикстуры сессий читаются без изменений.

### 2. Tool API и реестр инструментов

- Тесты `internal/app/tool_registry_test.go`:
  - регистрация провайдеров/наборов, дубликаты и ошибки;
  - выбор `default`/`read-only`/`coding`/`orchestration`/`knowledge`/`mcp`,
    объединение наборов и `ExcludeTools`;
  - фильтрация `Definitions` и отказ в `Execute` выключенного/неизвестного
    инструмента;
  - агрегирование `Prepare` (changed names), `Close`, `ReadOnlyShell`,
    `DelegateNative`; закрытие при ошибке `Build`;
  - `LegacyBinding` сохраняет `NeedsApproval`/`Execute`/`Definitions`
    существующих обёрток; race-тест конкурентного вызова `Definitions`/`Execute`
    на агрегате (как сейчас в runtime).
- Реализовать `tool_registry.go`; перевести `nativetools.Tools` на
  `Provider`/`Binding`; обернуть `taskTools`, `knowledgeTools`,
  `mcpclient.Dynamic` через провайдеры (с сохранением `canSpawnAgents`,
  ChatWorkspace/ProjectKnowledge условий, late-bound `Emit`); передать в
  `NativeRuntimeConfig` `ToolPolicy` для `update_plan`/`ask_user`.
- `cmd/go-chamber` создаёт `Extensions` и регистрирует `workspace`, `mcp`,
  `agents`, `knowledge`; `native.Factory` собирает tools через реестр;
  legacy `Factory.Tools` оставить переходным fallback до этапа 5.
- Готово, когда: тесты реестра и существующие `nativetools`, `mcpclient`,
  `native/factory_test.go`, `native_runtime_test.go` зелёные; набор
  инструментов и их approval-политика при пустом preset-е совпадают с прежними
  (отдельный характеризующий тест).

### 3. Hooks: раннер и жизненный цикл Native

- Тесты `internal/app/hooks_test.go` и дополнения `native_runtime_test.go`:
  порядок событий `turn.before → step.before → step.after → tool.before →
  tool.after → turn.before... → turn.after`; `Order`/порядок регистрации;
  deny короткозамыкает цепочку; rewrite аргументов влияет на permission/item/
  Execute; rewrite output попадает в `Conversation.Messages` и item; `turn.before`
  deny не вызывает модель; `step.before.Instructions` только в запросе, не в
  истории; `tool.before` не обходит permission/read-only/approval; ошибки и
  паника fail-closed для before и notice для after; отмена контекста; hooks
  для `ask_user`/`update_plan`; race-тесты и тесты паники.
- Реализовать `hooks.go` и встроить вызовы в `NativeRuntime` по точной
  последовательности выше; `HookRunner` передаётся через
  `NativeRuntimeConfig`/`RuntimeProfile`.
- Готово, когда: тесты зелёные под `-race`, существующие сценарии turn/steer/
  review/compaction/goal не изменились; при отсутствии hooks поведение
  идентично.

### 4. Command API и команды preset

- Тесты `internal/app/command_registry_test.go`, `complete_test.go`,
  `native_runtime_test.go`:
  - регистрация/валидация/дубликаты/резерв имён;
  - диспетчер: `/goal` и `/compact` имеют приоритет; зарегистрированная команда
    с `Prompt` заменяет текст; `Handled` показывает `Reply` без модели; ошибка
    обработчика; неизвестная `/...` идёт модели; аргументы и `$ARGUMENTS`;
  - список команд в `Completer` для Native с preset-ом и без, для других
    агентов не меняется.
- Реализовать `command_registry.go`, преобразование `PresetCommand` в
  `CommandRegistration`, вызов диспетчера в `runTurn` (до добавления сообщения),
  наложение команд preset-а в `Completer.Commands`.
- Готово, когда: новые тесты и `router`/`complete`/`http` тесты команд зелёные;
  JSON-контракт `Command` не изменился.

### 5. Сервис preset-ов, SQLite и применение в Manager/Native

- Тесты `internal/app/agent_presets_test.go`, `internal/adapters/sqlite/agent_presets_test.go`
  (+ контракт репозитория в `apptest`), `manager_test.go`, `native/factory_test.go`:
  - валидация, scope personal/project, приоритет и резерв builtin, удаление;
  - миграции 0053/0054: свежая БД и апгрейд с 0052 с сохранением сессий;
  - создание сессии с preset-ом, ошибка неизвестного preset-а до создания;
  - `SetPreset`: retire idle runtime / restart при активном ходе/фоне;
  - fork и subagent наследуют preset; у сессии без preset поведение прежнее;
  - `Factory.Start` собирает инструкции (порядок: base → persona → workspace →
    подсказки), tool selection, command hooks и команды; при удалённом preset-е
    `Start` возвращает ошибку.
- Реализовать `domain.AgentPreset`-сервис поверх `AgentPresetRepo`, встроенные
  `default`/`reviewer`, `RuntimeProfile`, поля `StartRequest`/`ManagerConfig`,
  обновить `sessionRepo` и миграции, `native.Factory` использовать профиль.
- Готово, когда: все unit/contract-тесты зелёные, `native-local-instructions`
  и существующие factory-тесты не деградировали; сессии без preset-а проходят
  `runtime_contract_test.go` без изменений.

### 6. Command hooks адаптер (внешний hook API)

- Тесты `internal/adapters/hooks/command_test.go`:
  - JSON stdin/out для всех событий; deny/modify args/output/instructions;
  - timeout убивает процесс/детей; ненулевой exit/битый JSON/пустой stdout;
    лимиты вывода; контекстная отмена; cwd; отсутствие shell-инъекций в args;
    ошибки before fail-closed, after — notice.
- Реализовать адаптер, собирающий `app.Hook` из `PresetHook`; проверка
  конфигурации в `AgentPresets`; подключение к `RuntimeProfile` после
  in-process хуков; документация протокола в `docs/extensions.md`.
- Готово, когда: тесты адаптера и интеграционный тест Native с preset-hook
  (deny/rewrite/ошибка) зелёные под `-race`.

### 7. HTTP API

- Тесты `internal/adapters/http/agent_presets_test.go`, дополнения
  `sessions_test.go`, `complete_test.go`:
  - CRUD preset-ов с auth, scope personal/project, ошибки 400/404;
  - `GET /api/native/tool-sets`; preset в `POST /api/sessions`; 400 при
    неизвестном preset/не-Native; `POST /api/sessions/{id}/preset`;
  - команды сессии включают preset-команды; snapshot содержит `preset`.
- Реализовать роуты и подключить в `cmd/go-chamber`; обновить типы web API.
- Готово, когда: HTTP-тесты зелёные, ручной/`httptest` сценарий create → send →
  switch preset корректен; существующие маршруты и статусы не меняются.

### 8. Web UI

- Vitest:
  - `web/src/lib/api.test.ts` — новые вызовы/тела запросов;
  - `AgentPresetsSettings.test.tsx` — загрузка, создание/редактирование/удаление,
    read-only builtin, ошибки валидации, scope;
  - `NewSessionDialog`/`SessionDetails` тесты — select preset-а только для
    Native, передача `preset`, смена preset-а, отсутствие регрессии без
    preset-ов;
  - `settingsCatalog` — поиск «agent presets», покрытие `src/lib`/`src/stores`
    и карточек запросов ≥ 80% строк и ветвей (гейт).
- Реализовать API-клиент, настройки, выбор при создании, показ/смену в
  Session details.
- Готово, когда: `cd web && npm run test:cov`, lint/typecheck зелёные,
  мобильная вёрстка форм не ломает существующие Playwright layout-тесты.

### 9. E2E, документация, итоговая проверка

- Playwright:
  - `agent-presets.spec.ts`: через UI/API создать preset с персоной и
    `read-only`/исключением `bash`, создать Native-сессию с ним; расширить
    `e2e/fixtures/native-provider.mjs` пробами, проверяющими `body.tools` и
    текст инструкций; убедиться, что bash отсутствует, персона пришла, после
    reload preset сохранился, смена preset-а применяется со следующего хода,
    сессия без preset-а имеет прежний набор инструментов;
  - `native-commands.spec.ts`: preset-команда появилась в `/api/sessions/{id}/commands`
    и композере, отправка `/name arg` подставляет prompt/даёт reply;
  - `native-hooks.spec.ts`: preset с command hook (скрипт в temp-каталоге):
    `tool.before` deny показывается как ошибка инструмента, `tool.after`
    подменяет вывод в транскрипте, timeout/битый JSON даёт notice;
  - существующие `hooks.spec.ts` (Claude/Codex), `native.spec.ts`,
    `native-mcp.spec.ts`, `native-runtime-settings.spec.ts`,
    `native-local-instructions.spec.ts`, `complete.spec.ts` остаются зелёными.
- Документация: `docs/extensions.md` (Go API, tool sets, hooks, порядок
  событий, протокол command hooks, ограничения) и раздел в
  `docs/native-runtime.md`.
- `make check` (линтеры, Go race-тесты, покрытие, tsc, полный Playwright).

## Тестирование по TDD

- **Domain**: валидация value objects, snapshot/serialization, наследование
  preset в fork; без I/O, только stdlib.
- **App unit/race**: реестр инструментов и фильтрация, хуки (порядок, deny,
  rewrite args/output, fail-closed/fail-open, паника, отмена, таймаут),
  команды, preset-сервис, `NativeRuntime`-интеграция, `Manager.SetPreset`,
  `Factory.Start`; `go test -race ./internal/app/...`.
- **Contract**: `apptest`-контракт для `AgentPresetRepo` (sqlite + будущие
  реализации); существующие `RuntimeContract` для Claude/Codex/OpenCode/Native
  как регрессионный барьер; golden-тест набора инструментов Native при пустом
  preset-е.
- **Adapters**: `nativetools` (инструменты/approval как раньше + провайдер),
  `mcpclient` (Prepare/changed/Close/отключённый mcp не стартует),
  `native` (инструкции/наследование/ошибки), `hooks/command` (протокол,
  процессы, лимиты), `sqlite` (миграции 0053/0054, апгрейд),
  `http` (CRUD, валидации, auth, create/switch preset).
- **Vitest**: API-клиент, настройки preset-ов, выбор preset-а, session details,
  поиск настроек; порог ≥ 80% строк и ветвей для `src/stores`, `src/lib` и
  карточек запросов.
- **Playwright**: минимум три новых сценария (preset tool set/persona,
  preset-команды, command hooks) + прогон существующих; детерминированно на
  фейковых CLI и `native-provider.mjs`, без реальных подписок.
- **Правило**: каждый этап добавляет тесты до кода; для каждого пользовательского
  изменения есть минимум один e2e-сценарий по правилам AGENTS.md.

## Риски, edge cases, миграции и обратная совместимость

- **Порядок hooks и безопасность**: `tool.before` не может ослабить
  permission/approval; before-ошибки fail-closed, after-ошибки не откатывают
  побочные эффекты; паника не роняет процесс; hooks для `update_plan`/`ask_user`
  не должны ломать существующие request-ы. Отдельно тестировать, что при
  отсутствии hooks и preset-ов `NativeRuntime` ведёт себя побайтно как прежде
  (кроме добавленных проверок policy).
- **Command hooks — произвольное исполнение кода**: как локальные MCP-серверы,
  это доверенная настройка владельца; нужны предупреждение в UI/документации,
  отсутствие shell, лимит вывода/таймаут, убийство группы процессов, запрет
  хранения секретов в preset-ах.
- **Динамические инструменты MCP и grants**: `Prepare` должен по-прежнему
  возвращать changed-имена для инвалидации `grants`; выключенный набор `mcp`
  не должен запускать/держать MCP-процессы; исключённые имена не должны
  переходить в `Definitions` и не должны исполняться; дубликаты имён —
  ошибка запуска, а не тихое перекрытие.
- **Runtime capabilities**: агрегат `NativeTools` обязан пробрасывать
  `Prepare`, `Close`, `ReadOnlyShell`, `DelegateNative`, иначе сломаются
  MCP-сессии, read-only shell, уборка при завершении и Delegate task; `Emit`
  для `taskTools` должен быть late-bound (runtime создаётся после сборки tools).
- **Удалённый preset**: не откатываться к более мощному `default` (fail-closed);
  показывать понятную ошибку и давать выбрать новый preset. Переключение
  preset-а во время хода/фона — только на следующий ход (как смена permission
  mode), активный ход не обрывается.
- **Наследование**: fork и subagent наследуют preset; если preset исключает
  `agents`, родитель не может породить subagent, но уже существующие дети
  продолжают работать; дочерний агент с `read-only` набором не получает
  write/edit/bash даже если permission mode — auto.
- **Совместимость**: пустой `preset` во всех старых сессиях/событиях; новые
  JSON-поля `omitempty`; миграции только добавляют таблицу/колонку с default;
  `POST /api/sessions` без `preset` работает как раньше; CLI-адаптеры не
  затрагиваются; `/api/sessions/{id}/commands` сохраняет прежнюю форму.
- **Производительность**: провайдеры собираются один раз на `Start`, hooks
  выполняются последовательно в goroutine хода; command hooks — отдельный
  процесс на вызов (документировать стоимость и использовать timeout).
- **Конкурентность**: один `Hook`/`ToolProvider` может обслуживать несколько
  сессий; требования потокобезопасности и race-тесты общие для хуков и
  реестров.

## Открытые вопросы и оценка

### Открытые вопросы

1. Нужны ли presets для не-Native агентов (через их CLI-флаги/файлы настроек)
   после появления capability-дескрипторов у адаптеров? В v1 осознанно только
   Native.
2. Нужны ли модель/effort/permission mode как поля preset-а с явным
   приоритетом относительно выбора пользователя? Сейчас вынесено, чтобы не
   смешивать композицию возможностей и права.
3. Достаточно ли пользователю UI-формы для hooks/commands или в v1 приемлемо
   редактирование hooks/commands через API/JSON-поле? (План закладывает
   минимальную форму/JSON с валидацией.)
4. Нужны ли пользовательские именованные tool sets (сейчас — встроенные наборы
   + исключения) и сохранение hook-событий в durable event log для аудита?
5. Нужен ли `ToolHost` (ask user/emit item) в публичном tool API для будущих
   инструментов PLAN2/PLAN5, или достаточно текущих closures/`ToolBuild`?

### Сложность и зависимости

- Общая сложность: **L** (крупное изменение ядра Native, но без переписывания
  цикла и без изменения протоколов внешних адаптеров). Ориентир: этапы 1–2 и
  5 — M, этап 3 и 6 — M/L (хуки + внешний протокол), 4/7/8/9 — S/M.
- Основные зависимости внутри плана: 2 → 4/5, 3 → 5/6, 5 → 6/7/8, 7 → 8,
  всё → 9.
- От других пунктов PLAN.md:
  - **PLAN2/PLAN3/PLAN4/PLAN5** зависят от PLAN1: новые инструменты
    регистрируются провайдерами/наборами (`web`, `lsp`, `jobs`, `todo`),
    политики/таймауты могут использовать hooks; PLAN5 получает наследование
    preset-ов и tool sets для субагентов.
  - **PLAN6** (headless/ACP/SDK) переиспользует `Extensions`, `AgentPresets`,
    `CommandRegistry` и хосты событий; внешний JSON-RPC SDK сможет выставить
    этот же контракт.
  - **PLAN7** (логи/поиск) не блокирует PLAN1; при желании позже можно
    добавить аудит hook-событий в durable log.
  - **PLAN8/PLAN9** независимы; PLAN9 не нужно включать в preset-ы до решения
    открытого вопроса №2.
