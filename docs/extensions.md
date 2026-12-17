# Расширения go-chamber: инструменты, команды, hooks и agent presets

Документ описывает контракты PLAN1: единый in-process API инструментов и хуков,
реестр команд, сервис agent presets и внешний протокол command hooks. Всё работает
для Native-агента; Claude/Codex/OpenCode сохраняют собственные hooks, команды и
права.

## Границы и принципы

- Go API расширений живёт в `internal/app` (`ToolRegistry`, `HookRunner`,
  `CommandRegistry`, `AgentPresets`, фасад `Extensions`) и собирается в composition
  root `cmd/go-chamber`. Он предназначен для встроенных адаптеров и будущего SDK
  (PLAN6), а не для динамической загрузки `.so`/Go-плагинов.
- Наружу без пересборки расширение дают:
  - MCP-серверы (`internal/adapters/mcpclient`) — внешние инструменты;
  - command hooks в preset — внешние процессы по JSON-протоколу;
  - HTTP API preset-ов, tool sets и команд.
- Слои сохраняются: `domain → app → adapters`. `internal/app` не импортирует
  адаптеры; адаптер `internal/adapters/hooks` превращает `domain.PresetHook` в
  `app.Hook` через `PresetHookFactory`, переданный в `AgentPresets.WithHookFactory`.
- Persona/инструкции preset-а **не являются границей безопасности**: они не
  включают выключенные инструменты и не обходят permission rules, read-only
  режим или approval. `tool.before` может только запретить вызов или изменить
  аргументы.

## Инструменты (`app.ToolRegistry`)

```go
type Tool struct {
    Spec          domain.ModelTool
    Group         string // files | shell | plan | interaction | agents | knowledge | mcp
    NeedsApproval func(domain.ModelToolCall) bool
    Execute       func(ctx context.Context, call domain.ModelToolCall) (string, error)
}

type ToolSet struct {
    Name, Description string
    Groups            []string
    Tools             []string
}

type ToolProvider interface {
    Name() string
    Build(ctx context.Context, build ToolBuild) (ToolBinding, error)
}

type ToolBuild struct {
    Request      StartRequest
    Conversation ConversationMeta // ID, Parent, Depth, Background, Model, Effort, PermissionMode, ChatWorkspace
    Preset       domain.AgentPreset
    Emit         func(domain.Event)
    Selected     ResolvedToolSelection // заполняет реестр
}

type ToolBinding interface {
    Tools() []Tool
}
```

Необязательные возможности `ToolBinding` определяются type assertion:

- `Prepare(context.Context) ([]string, error)` — переподключение динамических
  источников (MCP). Возвращает имена изменившихся инструментов; runtime
  инвалидирует связанные session grants. После `Prepare` агрегатор перечитывает
  `Tools()` всех bindings, чтобы увидеть новый каталог MCP.
- `Close() error` — уборка при закрытии runtime/ошибке сборки.
- `ReadOnlyShell() NativeReadOnlyShell` — sandbox-оболочка для read-only mode.
- `DelegateNative(ctx, input, title) (domain.SessionSnapshot, error)` — кнопка
  **Delegate task**; при выключенной группе `agents`/`spawn_agent` возвращает
  `ErrNativeDelegationUnavailable`.

`ToolRegistry`:

- `RegisterProvider` и `RegisterToolSet` проверяют непустые имена и дубликаты.
- `NewToolRegistry()` регистрирует встроенные наборы:

| Набор | Что выбирает |
|---|---|
| `default` | все стандартные группы: `files`, `shell`, `plan`, `interaction`, `agents`, `knowledge`, `mcp` |
| `read-only` | только `read`, `ls`, `find`, `grep` + группы `plan`, `interaction`, `knowledge` |
| `coding` | группы `files`, `shell`, `plan`, `interaction` |
| `orchestration` | группа `agents` (`spawn_agent`, `list_models`, `wait_agent`, `send_agent`, `stop_agent`) |
| `knowledge` | группа `knowledge` (`project_knowledge`) |
| `mcp` | группа `mcp` (динамические инструменты MCP) |

- Пустой `ToolSelection` (`ToolSets` пуст) эквивалентен набору `default` —
  обратная совместимость с сессиями без preset-а.
- `ExcludeTools` исключает конкретные имена (включая динамические
  `mcp_<server>_<tool>` и runtime-инструменты `update_plan`, `ask_user`).
- `Build(ctx, build, selection)` открывает все провайдеры, объединяет инструменты,
  отклоняет дубликаты имён между провайдерами с понятной ошибкой и при ошибке
  закрывает уже открытые bindings. Провайдеры получают `build.Selected`, чтобы
  `mcpclient.Provider` не открывал соединения при выключенной группе `mcp`.
- Агрегат `NativeTools` отдаёт `Definitions()` только выбранных инструментов,
  маршрутизирует `NeedsApproval`/`Execute` по имени и отклоняет вызов
  выключенного или неизвестного инструмента как `unknown tool "..."`.
- `update_plan` и `ask_user` остаются runtime-инструментами, но получают группы
  `plan`/`interaction`, участвуют в фильтрации через `NativeRuntimeConfig.ToolPolicy`
  и проходят hooks `tool.before`/`tool.after`.
- `LegacyBinding(base NativeTools, groups map[string]string, names []string)`
  адаптирует старые обёртки, сохраняя `Definitions`/`NeedsApproval`/`Execute` и
  необязательные `Prepare`/`Close`/`ReadOnlyShell`/`DelegateNative`.

Встроенные провайдеры в composition root:

- `nativetools.Provider` — `workspace` (файлы и shell);
- `mcpclient.Provider` — `mcp` (ленивое подключение в `Prepare`);
- `native.KnowledgeProvider` и `native.TasksProvider`
  (`Factory.RegisterProviders`) — `knowledge` и `agents`.

## Hooks (`app.HookRunner`)

```go
type Hook struct {
    Name  string
    Order int // меньше — раньше; при равенстве — порядок регистрации
    TurnBefore func(context.Context, TurnBeforeEvent) (TurnDecision, error)
    TurnAfter  func(context.Context, TurnAfterEvent) error
    StepBefore func(context.Context, StepBeforeEvent) (StepDecision, error)
    StepAfter  func(context.Context, StepAfterEvent) error
    ToolBefore func(context.Context, *ToolBeforeEvent) (ToolDecision, error)
    ToolAfter  func(context.Context, *ToolAfterEvent) (ToolResultDecision, error)
}
```

### События и решения

| Событие | Когда | Вход | Решение |
|---|---|---|---|
| `turn.before` | после разбора `/goal`, `/compact` и команд, до `Conversation.Messages` и `persist` | текст/изображения, preset, cwd, sessionId, turnId | `Deny` + правило/причина (ход завершается без модели, notice), `Feedback` (notice), `Instructions` (добавляется к instructions запросов этого хода, не в историю) |
| `turn.after` | после `persist` результата, до `EventTurnEnded` | результат хода, текст | наблюдение/побочные эффекты; ошибки — notice, результат не меняется |
| `step.before` | в начале итерации после steering/goal/persist/compaction, до `infer` | шаг, модель, effort, доступные инструменты, размер контекста | `Deny` (ход завершается ошибкой без запроса), `Instructions` (добавляется в `ModelRequest.Instructions` только этого запроса) |
| `step.after` | после ответа модели и фиксации unknown outcome tool calls, до выполнения инструментов | текст, usage, имена вызовов, шаг, модель/effort | наблюдение; ошибки — notice |
| `tool.before` | после проверки Policy/существования инструмента, до PermissionRule, read-only и approval | копия `domain.ModelToolCall` | `Deny` + причина (инструмент не выполняется, модель и item получают ошибку), `Arguments` (JSON-валидируемая замена аргументов; последовательно применяется к следующим хукам, permission/item/execute) |
| `tool.after` | после выполнения инструмента (включая `ask_user` и `update_plan`), до записи результата в историю и item | call, output, error, exitCode | `Output` (замена текста для модели и item), `Feedback` (дописывается к выводу); exit code/факт ошибки не меняются |

Порядок вызова детерминирован: in-process hooks сортируются по `Order`, затем по
индексу регистрации; hooks, добавленные через `WithTail` (command hooks preset-а),
идут после них в порядке конфигурации.

- **Before-хуки fail-closed**: ошибка, паника, таймаут, отмена контекста или
  невалидные аргументы `tool.before` превращаются в отказ: ход/шаг не вызывает
  модель, инструмент не выполняется. Раннер перехватывает панику.
- **After-хуки fail-open**: ошибка/паника пишется notice-ом в транскрипт
  (`Hook "<name>" failed: ...`), уже выполненное действие и результат сохраняются.
- Отменённый контекст останавливает цепочку. Один `HookRunner`/`Hook` может
  вызываться из нескольких сессий concurrently: держите in-process hooks без
  незащищённого mutable state.
- Hooks не могут «разрешить» инструмент: `tool.before` не отменяет
  PermissionRule, read-only режим, approval или session grants.

### Порядок в `NativeRuntime.runTurn`

1. Разбор `/goal`, `/compact` и зарегистрированных команд.
2. `turn.before`.
3. Пользовательское сообщение и `persist`.
4. Каждый шаг: steering/goal/persist/чистка tool outputs/compaction →
   `step.before` → `infer` (+ измерения) → `step.after` → для каждого tool call:
   `tool.before` → PermissionRule → read-only/approval/grants → execute →
   `tool.after` → запись результата и `persist`. Unknown outcome по-прежнему
   коммитится до выполнения.
5. `finish steering`, пауза цели, `Busy=false`, `persist`.
6. `turn.after` (ошибки — notice).
7. `EventTurnEnded`, `OnTurnEnd`.

При отсутствии hooks и preset-а поведение Native совпадает с прежним.

## Внешние command hooks (`internal/adapters/hooks`)

`hooks.New(domain.PresetHook) app.Hook` создаёт callback только для указанного
события. Процесс запускается **без shell** (`exec.Command`, аргументы отдельно),
с `cwd` сессии из события, наследуя окружение go-chamber; секреты в preset не
хранятся. На каждый вызов создаётся отдельный процесс — учитывайте стоимость и
задавайте timeout.

### Вход (stdin, один JSON)

Общие поля: `event`, `sessionId`, `turnId`, `step`, `preset` (ID), `cwd`.

| Событие | Дополнительные поля |
|---|---|
| `turn.before` | `text` |
| `turn.after` | `text`, `result` |
| `step.before` | `step`, `tools`, `model`, `effort` |
| `step.after` | `step`, `text`, `usage`, `toolCalls`, `model`, `effort` |
| `tool.before` | `tool: {id, name, arguments}` |
| `tool.after` | `tool`, `output`, `error` (если есть), `exitCode` (если есть) |

### Выход (stdout, JSON или пусто)

```json
{"decision":"deny","reason":"no writes"}
{"arguments":{"path":"safe.txt"}}
{"output":"replacement","feedback":"extra note"}
{"instructions":"check tests first"}
```

- `tool.before`: `{"decision":"deny","reason":"..."}` или `{"arguments":{...}}`
  (аргументы валидируются как JSON; `"decision":"allow"` допустим как отсутствие
  решения).
- `tool.after`: `{"output":"...","feedback":"..."}`.
- `step.before`: `{"instructions":"..."}` или `{"decision":"deny","reason":"..."}`.
- `turn.before`: `{"decision":"deny","reason":"..."}` (также поддерживаются
  `feedback`/`instructions`).
- `turn.after` и `step.after`: stdout игнорируется.
- Пустой stdout — отсутствие решения. Невалидный JSON, неизвестное `decision`,
  ненулевой exit code или timeout — ошибка хука: fail-closed для `before`,
  fail-open notice для `after`.

Ограничения исполнения: timeout из `timeoutSeconds` (1..60, по умолчанию 10 с),
вывод ограничен 64 KiB (stdout/stderr; переполнение stdout при разборе решения —
ошибка), процесс запускается в отдельной группе процессов и при timeout/отмене
контекста убивается вместе с детьми (`SIGKILL` процессной группе).

## Команды (`app.CommandRegistry`)

```go
type CommandRegistration struct {
    Command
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

- Имя команды: `[a-z0-9_-]{1,32}`; дубликаты и зарезервированные имена
  (`compact`, `goal`, `handoff-review`) отклоняются `RegisterCommand`.
- Preset-команды — декларативные prompt-команды `domain.PresetCommand`
  (`name`, `description`, `argumentHint`, `prompt`). `PresetCommandRegistration`
  подставляет аргументы вместо `$ARGUMENTS`; если плейсхолдера нет и аргументы
  непусты, дописывает их через `\n\n`. `EffectiveCommands` объединяет глобальный
  реестр с командами preset-а (preset перекрывает одноимённую глобальную команду).
- Диспетчеризация в Native: сначала встроенные `/goal` и `/compact`, затем
  обработчик из реестра, иначе текст идёт модели как раньше (включая `/skill`).
  `Handled` показывает `Reply` notice-ом и завершает ход без модели; `Prompt`
  подменяет текст запроса; ошибка handler-а показывает notice и завершает ход без
  модели.
- `Completer.Commands` для Native отдаёт `GET /api/sessions/{id}/commands` =
  встроенные команды + skills + зарегистрированные команды + команды выбранного
  preset-а; preset-команда побеждает одноимённый skill. Claude/Codex/OpenCode
  получают только собственные команды.
- Внешний запускатель команд MCP (`app.CommandRunner`) использует отдельный тип
  `app.CommandRunResult` (`stdout`, `stderr`, `exit_code`, truncation).

## Agent presets (`domain.AgentPreset`, `app.AgentPresets`)

```go
type AgentPreset struct {
    ID           PresetID        `json:"id"`
    Name         string          `json:"name"`
    Description  string          `json:"description,omitempty"`
    Agent        AgentKind       `json:"agent"` // v1: только "native"
    Instructions string          `json:"instructions,omitempty"`
    ToolSets     []string        `json:"toolSets,omitempty"`
    ExcludeTools []string        `json:"excludeTools,omitempty"`
    Commands     []PresetCommand `json:"commands,omitempty"`
    Hooks        []PresetHook    `json:"hooks,omitempty"`
}
```

`PresetHook`: `{name?, event, command, args?, timeoutSeconds?}`; события
`turn.before`, `turn.after`, `step.before`, `step.after`, `tool.before`,
`tool.after`.

### Валидация

- `id`: `[a-z0-9_-]{1,32}`; имя 1..80 без пробелов по краям; `agent` только
  `native`; инструкции ≤ 32 KiB; описание ≤ 1024 байт.
- `toolSets` должны существовать в `ToolRegistry.ToolSets()`; `excludeTools` —
  имена `[a-zA-Z0-9_-]{1,64}` (динамические MCP-имена допустимы).
- Команд ≤ 32, имена уникальны и не зарезервированы, `prompt` 1..16 KiB.
- Hooks ≤ 16, событие валидно, `command` непуст без пробелов по краям, `args` ≤ 32,
  timeout 1..60.
- Общий JSON конфигурации ≤ 64 KiB. HTTP-декодер preset-ов отклоняет неизвестные
  поля (`DisallowUnknownFields`).

### Scope, хранение и резолв

- Built-in preset-ы в коде: `default` (`ToolSets: ["default"]`, пустые инструкции)
  и `reviewer` (`ToolSets: ["read-only"]`, persona ревьюера без права менять
  файлы). Их ID зарезервированы, перезапись/удаление запрещены.
- Личные (`project=""`) и проектные preset-ы хранятся в SQLite
  (`agent_presets(project, id, body)`, миграция `0053_agent_presets.sql`).
  Сессия хранит `preset_id` (`0054_session_preset.sql`, пустое значение = прежнее
  поведение без preset-а).
- Проект определяется как в Native permission rules: корень основного checkout
  для worktree, иначе канонический `cwd` (symlinks разрешаются через
  `filepath.EvalSymlinks` в composition root); standalone-чаты не имеют
  проектного scope. Приоритет при совпадении ID: project → personal → builtin.
- `ResolveFor`/`ResolveAt` возвращают `ErrPresetNotFound` для неизвестного ID и
  `ErrInvalidPreset` для сохранённого preset-а, который больше не проходит
  валидацию (например, удалён tool set). `Factory.Start` при удалённом/невалидном
  preset-е завершается ошибкой fail-closed, без отката к `default`.
- Preset наследуется при fork внутри Native и дочерними Native-сессиями
  (субагентами); при fork в другого агента preset сбрасывается.

### RuntimeProfile и сборка Native

`AgentPresets.Profile`/`BuildRuntimeProfile` собирают `RuntimeProfile`:

- `Preset`, `Instructions` (персона);
- `ToolSelection` (`ToolSets`, `ExcludeTools`), `Selection` (разрешённые
  группы/имена) и `ToolPolicy` (`update_plan`, `ask_user`);
- `Hooks`: глобальные in-process hooks + command hooks preset-а (через
  `PresetHookFactory`, в порядке конфигурации);
- `Commands`: эффективный `CommandRegistry` (глобальный + prompt-команды preset-а).

`native.Factory.Start` строит системный prompt в порядке: базовый текст → persona
preset-а → workspace instructions/skills → подсказки. Подсказка про `update_plan`
добавляется только если включён этот инструмент; про `spawn_agent` — только если
включена группа `agents` (и сессия корневая). Выбор инструментов идёт через
`ToolRegistry.Build`; `NativeRuntime` получает `HookRunner`, `ToolPolicy`,
`CommandRegistry` и `Preset`.

### Смена preset-а и API

- `POST /api/sessions` принимает необязательное `"preset": "<id>"`; неизвестный
  preset или preset у не-Native сессии — 400 до создания сессии.
- `POST /api/sessions/{id}/preset` (`{"preset":"<id>"}`, пустая строка сбрасывает)
  для Native: если runtime простаивает, он выводится и следующий `Start` соберёт
  новые instructions/tools/hooks; если ход или фон активны — помечается restart
  на следующий ход без обрыва текущего. Для не-Native — 400
  `ErrPresetUnsupported`.
- `GET /api/native/tool-sets` — метаданные наборов, групп и стандартных имён
  инструментов (без секретов).
- `GET /api/agent-presets?session=<id>` или `?cwd=<dir>` — `{project?, presets:
  [{...AgentPreset, scope, builtIn}]}` (builtin + personal + project).
- `PUT /api/agent-presets/{scope}/{id}` (`personal`|`project`) и
  `DELETE /api/agent-presets/{scope}/{id}`; для project нужен `?session=` или
  `?cwd=`. Ошибки валидации/scope/reserved builtin — 400; неизвестный session при
  list — 404; удаление отсутствующего — 404.
- Сессия в `GET /api/sessions`/событиях получает необязательное поле `preset`;
  старые JSON-сессии без него читаются без изменений.

## Ограничения v1

- Presets/hooks/tool sets/команды применяются только к Native; в циклы
  Claude/Codex/OpenCode ничего не инжектируется, их `ItemHook` не меняется.
- Preset не задаёт модель, effort, permission mode или reviewer: это отдельные
  настройки сессии.
- Пользовательские именованные tool sets не редактируются через UI: доступны
  встроенные наборы и `excludeTools`.
- Нет динамических Go-плагинов/marketplace и моста «внешний процесс как tool»
  (для внешних инструментов используйте MCP).
- Persona и hooks — доверенная настройка владельца; command hooks исполняют
  произвольный локальный код с правами пользователя go-chamber.
