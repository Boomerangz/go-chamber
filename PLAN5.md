# PLAN5 — Оркестрация и субагенты

> **Синхронизация с `main` (2026-12-18, коммит `409744b8`):**
> - Зависимости из Волны 1 (`PLAN1`–`PLAN3` и `PLAN6`–`PLAN9`) уже реализованы в `main`:
>   - реестр инструментов и наборы в `internal/app/tool_registry.go` (`ToolRegistry`, `ToolProvider`, `ToolBinding`, `standardToolGroups`);
>   - `app.HookRunner` (`internal/app/hooks.go`), `app.AgentPresets` (`internal/app/agent_presets.go`), `Factory.RegisterProviders` (`internal/adapters/native/providers.go`);
>   - таймауты инструментов (`Tool.Timeout`), `repeat-tool-reminder` (`internal/app/native_repeat.go`), `todo_write` (`internal/app/native_todo.go`), goal/schedule tools и кросс-сессионные инструменты (`internal/adapters/native/session_tools.go`).
> - **Актуальный номер SQLite-миграции:** последняя миграция в `main` — `0063_session_step_limit.sql`. Все упоминания `0057_team_tasks.sql` ниже читать как **`0064_team_tasks.sql`** (или следующий свободный номер при фактическом мерже).
> - Раздел «Текущее состояние по коду» ниже отражает срез до Волны 1; перед стартом реализации этапов 1–6 ориентироваться на актуальные сигнатуры `NativeRuntimeConfig`, `ToolRegistry` и `Factory` на `main`.

Связь с макропланами: пункт 5 [PLAN.md](PLAN.md) («Оркестрация и субагенты», приоритет P0, Волна 2),
зависит от [PLAN1.md](PLAN1.md) (реестр инструментов, `ToolProvider`/tool sets,
hooks, command/preset, наследование preset) и [PLAN3.md](PLAN3.md) (core runtime
tools, `ToolPolicy`, таймауты инструментов, `todo_write`, проекции и события).
[PLAN2.md](PLAN2.md) не обязателен для старта, но его инструменты автоматически
становятся доступны как шаги workflow после появления реестра PLAN1.
Существующие multi-run, fusion и auto-review не переделываются: план добавляет
оркестрацию поверх них и явно указывает точки пересечения.

## Цель и границы

Цель — довести оркестрацию Native до рабочего уровня дерева агентов и
модельных сценариев:

1. **Вложенные субагенты**: глубина больше одного (по умолчанию root → child →
   grandchild, т.е. `Depth <= 2`), лимиты на дерево, наследование прав/preset,
   рекурсивная отмена и корректное восстановление после рестарта.
2. **Общая доска задач (agent teams)**: durable-задачи дерева субагентов с
   зависимостями, владельцем, статусами, CAS-ревизиями и UI/событиями; общая для
   root и всех Native-потомков.
3. **Workflow/fan-out**: модель пишет декларативный JSON-сценарий (шаги
   `agent`/`tool`, `foreach`, шаблоны данных), Go-движок исполняет его с
   лимитами агентов/параллелизма/времени/вывода; PTC-подобные программы поверх
   инструментов ограничены декларативными tool-шагами (без произвольного
   исполняемого кода).
4. **Делегирование из Native во внешние CLI-агенты**: root/вложенный Native
   может породить дочернюю сессию Claude Code, Codex или OpenCode через
   существующие адаптеры; ребёнок — полноценная Session со своей историей,
   вложением в дерево UI, разрешениями и жизненным циклом.

### Что входит

- `spawn_agent` с полем `agent` (`native|claude|codex|opencode`, default
  `native`), вложенность Native-субагентов, `list_agents`, дерево-локальный
  лимит активных, рекурсивный interrupt/stop и лимит глубины.
- Сервис `TeamBoards` (задачи, зависимости, owner, статусы, ревизии), SQLite-
  миграция, инструменты `team_task_create/list/get/update`, событие
  `team.task`, `GET /api/sessions/{id}/team` и панель доски в UI.
- Ядро workflow: разбор/валидация JSON-спеки, шаблоны `args`/`steps`/`item`,
  шаги `agent` (Native-дети, fan-out по `foreach`) и `tool` (через обычный
  конвейер разрешений/approval/hooks/таймаутов), лимиты и отмена.
- Внешнее делегирование через `app.ChildAgents`/Manager: маппинг Native-режима
  прав в режим целевого CLI, запрет OpenCode вне `full-access`, фоновая
  доставка завершения родителю, `wait_agent`/`send_agent`/`stop_agent` для
  внешних детей, `list_models` с учётом агента, UI-диалог делегирования.
- Обновление `docs/native-runtime.md` (раздел субагентов/оркестрации).

### Что явно не входит

- SSH exec hosts, browser-use/computer use, desktop, i18n, TTS/voice,
  IM-коннекторы, LiveShare, marketplace, новые LLM-провайдеры Native,
  workspace-write sandbox.
- Произвольные JS/TS-программы (`run_code` в смысле dsh PTC) и встраивание
  Node/goja в v1 (см. границы в разделе workflow).
- Автономная система имён агентов уровня dsh (`lead/agent-1/...`) — в v1
  идентичность задач и API — `SessionID`/`ConversationID`, а отображаемое имя —
  заголовок сессии.
- Управление задачами доски из UI (изменения — только инструментами агентов;
  UI read-only), автоматическое освобождение задач при удалении/остановке
  владельца, файловые локи по `writeScopes` (только advisory-предупреждения).
- Фоновая работа workflow (`run_in_background`) и журналирование/резюм
  workflow-прогонов после рестарта.
- Вложенные workflow (workflow внутри workflow или вызов workflow из
  субагента), внешние CLI-агенты как `agent`-шаги workflow (в v1 только Native;
  внешние делегируются через `spawn_agent`/UI).
- Изменения протоколов Claude/Codex/OpenCode и их собственных субагентов.

## Текущее состояние по коду

Факты по прочитанному коду (без предположений):

### Домен и Native-субагенты

- `internal/domain/model.go`: `Conversation` хранит `ID`, `Model`, `Effort`,
  `Messages`, `Parent`, `Busy`, `PendingPrompt`, `PermissionMode`, `Depth`,
  `LastError`, `Usage`, `Goal`, `Title`, `Background`. Поля `Parent` и `Depth`
  уже персистятся в JSON `native_conversations`; `SessionID` приложения в
  `Conversation` не хранится.
- `internal/adapters/native/tasks.go`:
  - `taskTools` — обёртка над базовыми `NativeTools`; `Definitions()` отдаёт
    `spawn_agent` и `list_models` только при `canSpawnAgents`, а `wait_agent`,
    `stop_agent`, `send_agent` — всегда.
  - `canSpawnAgents` (строки 405–409): `conversation.Parent == "" &&
    conversation.Depth == 0` — только корень. Дочерние инструкции в
    `factory.go` прямо запрещают субагенту делегировать.
  - `spawn()` создаёт `Conversation` с `Parent: t.parent.ID`,
    `Depth: t.parent.Depth + 1`, `PendingPrompt: task`, `Busy: true`,
    `Background`, `Title`, `PermissionMode` (через
    `domain.NativeChildPermissionMode`), опционально `Model`/`Effort`;
    `Worktree` создаёт checkout через `Factory.StartChild` →
    `Manager.StartNativeChild`.
  - `reserveChild()` под `taskMu` считает активных (`Busy || PendingPrompt !=
    ""`) среди **всех** записей `f.tasks` (фактически глобально на Factory,
    не на дерево) и отклоняет пятый активный ребёнок («four native child agents
    are already active»).
  - `wait_agent`/`send_agent`/`stop_agent` принимают `id` = **Conversation ID**
    ребёнка, грузят его из `ConversationRepo` и проверяют
    `child.Parent == t.parent.ID` (только прямой родитель). `wait` опрашивает
    `ConversationRepo` каждые 50 мс и берёт последнее assistant-сообщение,
    поддерживает окно 30 с и обнаружение «не подключён после рестарта».
  - `reportToParent` доставляет результат фонового Native-ребёнка в идущий ход
    родителя через `SteerWithNotice` или новым ходом `SendBackgroundResult`,
    подавляет уведомление для `result.Stopped`; `TrackBackgroundTask`/finish
    счётчик ведётся в `Factory.Start` для `metadata.Background` при passive
    старте.
  - `interruptChildren(parent)` обходит `f.tasks` только на один уровень:
    подключённым вызывает `Interrupt`, неподключённым сбрасывает `Busy`/
    `PendingPrompt` и пишет `LastError`. Рекурсия получается лишь косвенно,
    если ребёнок успел подключиться и его собственный `OnInterrupt` сработал;
    ещё не подключённые внуки не отменяются.
  - `DelegateNative` (кнопка UI) вызывает `spawn` с `ownerInitiated: true` и
    `Background: true`.
- `internal/app/native_child.go`:
  - `DelegateNative` и `StartNativeChild` требуют **root** Native-сессию
    (`parent.ParentID() == ""`), `StartNativeChild` жёстко создаёт
    `domain.NewChildSession(id, domain.AgentNative, cwd, parentID)`.
  - `StartNativeChild` создаёт worktree (с откатом при ошибке/отмене), сохраняет
    ребёнка, вызывает `ensureRuntimeFor(ctx, child, req.ThreadID, true, false,
    nil)` (passive attach), публикует `EventSubagentSpawned`, откатывает
    сессию/worktree при ошибке.
  - `NativeChildRequest` содержит `ThreadID`, `Title`, `Model`, `Effort`,
    `PermissionMode`, `Worktree`, `WorktreeApprovedInMode`.
- `internal/adapters/native/factory.go`:
  - `Factory` держит `Repo ConversationRepo`, `Tools func(StartRequest)`,
    `StartChild` callback, карты `runtimes`/`tasks` (`taskMu`, `startMu`).
  - `Start` для нового/возобновлённого `Conversation` строит инструкции: root
    получает подсказку `update_plan` + `spawn_agent`, любой не-root — жёсткий
    запрет делегировать; оборачивает tools в `taskTools`, затем в
    `knowledgeTools` (если `ProjectKnowledge`); регистрирует runtime в
    `runtimes[conversation.ID]`, `tasks[conversation.ID] = parent`, настраивает
    `OnInterrupt: interruptChildren(id)`.
  - Fork сбрасывает `Parent=""`, `Depth=0`, `PendingPrompt`, `Busy`, `Goal`,
    `Usage`.
- `internal/domain/permission.go`: режимы Native `read-only|auto|full-access`;
  `NativeChildPermissionMode(parent, requested)` запрещает расширение прав
  ребёнка относительно родителя (пустой parent трактуется как `auto`).
  OpenCode в `permissionModes` отсутствует (`AcceptsPermissionMode(OpenCode,
  mode)` истинно только для пустого режима); `domain/delegate.go` прямо
  фиксирует, что go-chamber не управляет проверками OpenCode и не может
  заставить его спрашивать.
- `internal/domain/session.go`: `SessionSnapshot.ParentID` уже поддерживает
  дерево любой глубины; `web/src/lib/tree.ts` `sessionTree` рекурсивно строит
  дерево сессий, `sessions.ts` `shelvedIds`/`projectOf` ходят по цепочке
  parents с защитой от циклов. `Manager.DeleteSession` (`archive.go`)
  рекурсивно собирает `subtree` по `ParentID`, отказывает при running-сессии и
  удаляет потомков первыми.
- `internal/app/manager.go`:
  - `spawnSubagent` создаёт дочернюю сессию для **любого** агента по
    `EventSubagentSpawned` (его эмитят Claude/Codex/OpenCode для собственных
    субагентов) через `NewChildSession(parent.Agent(), ...)` + passive attach;
    это не связано с Native `Conversation.Depth`.
  - `sendInput`/`ensureRuntimeFor` умеют запускать/возобновлять любой
    `AgentKind` через `RuntimeFactory`/Router; `Manager.Steer`/`Interrupt`/
    `SetModel`/`SetPermissionMode` работают по SessionID.
  - `Manager.consume` перехватывает `EventSubagentSpawned`, `EventGoal`,
    `EventBackgroundWork`; `EventSubagentSpawned` создаёт сессию асинхронно.
- `internal/adapters/claude`, `codex`, `opencode`, `router`: полноценные
  `AgentRuntime`; Claude стартует с `--permission-mode` и `stdio` permission
  tool, Codex — `approvalPolicy`+`sandboxPolicy` пресетами, OpenCode отвечает
  на `permission.asked`, но его собственная политика по умолчанию может
  разрешать shell/edits без вопроса. Все три поддерживают пассивное
  подключение своих субагентов по native ID.
- `internal/adapters/http/native_child.go`: `POST /api/sessions/{id}/delegate`
  принимает `NativeDelegationInput{task, model, permissionMode, worktree}`;
  `web/src/components/chat/NativeDelegateDialog.tsx` — форма для root Native,
  модели Native из стора, режим прав Native, чекбокс worktree.

### Доска задач, project knowledge, цели, todo

- Общей доски задач для дерева субагентов нет. Есть три разных механизма,
  которые нельзя путать:
  - `project_knowledge` (`internal/app/project_knowledge.go`,
    `internal/domain/project_knowledge.go`, SQLite
    `project_knowledge`+`project_knowledge_dependencies`): проектные заметки,
    todo и планы, `DependsOn`/`Blocked`, `Revision`, привязка к сессии/плану;
    живёт на уровне проекта/checkout, а не дерева субагентов.
  - `update_plan` (`internal/app/native_plan.go`): план одного хода,
    `ItemPlan` в транскрипте.
  - `todo_write` из PLAN3: список задач одного `Conversation` (плановая
    проекция в `SessionSnapshot.Todos`, `EventTodo`).
- `internal/adapters/native/project_knowledge.go` — образец обёртки-провайдера
  с JSON-схемой, `DisallowUnknownFields`, approval на мутации.
- `internal/domain/event.go`: типы событий перечислены явно, `Event.Valid`
  проверяет payload; неизвестный тип отклоняется в `Manager.consume`.
- SQLite: последняя миграция `0052_rtc_settings.sql`; PLAN1 добавляет
  `0053`/`0054`, PLAN2 — `0055`, PLAN3 — `0056`. `Store.EraseSession`
  (`internal/adapters/sqlite/store.go`) удаляет записи сессии, включая
  `native_conversations`; таблицу новой доски нужно чистить там же.
- UI: `web/src/lib/events.ts` сворачивает события в `ChatState`, неизвестные
  типы просто обновляют `lastSeq`; `web/src/components/chat/` содержит
  `NativeGoal.tsx`, `NativeMessageQueue.tsx`, `Transcript.tsx`.

### Workflow/PTC и внешнее делегирование — чего нет

- Нет инструмента `workflow`, планировщика fan-out, шаблонов, лимитов
  параллелизма/времени; `run_code`/PTC отсутствует; отказ от Node в
  `docs/native-runtime.md` («без зависимости от Pi/Node»).
- Нет делегирования Native во внешние CLI: `spawn_agent` умеет только Native;
  `list_models` отдаёт только Native-модели; `wait/send/stop_agent` работают
  только с `ConversationRepo`; `StartNativeChild` жёстко `AgentNative` и root.
- Нет `list_agents`, дерево-локального учёта активных детей и рекурсивной
  отмены неподключённых потомков.
- Auto-review (`internal/app/auto_review.go` / `native_runtime.go`) уже
  блокирует `spawn_agent/wait_agent/send_agent/stop_agent` в auto-review-ходу;
  новые `workflow`/мутации доски должны попасть в тот же запрет.
- Multi-run/fusion/auto-review уже реализованы и покрыты тестами; их логика
  (группы запусков, слияние ответов/патчей, раунды ревью) в PLAN5 не
  дублируется.

## Детальный дизайн

### 1. Вложенные субагенты: глубина, лимиты, права, цели, отмена

#### Модель глубины и допустимость spawn

- Константы в `internal/domain/subagent.go` (без I/O):
  - `NativeSubagentMaxDepth = 2` — абсолютная глубина от root (`root = 0`,
    прямой ребёнок `1`, внук `2`; попытка `3` отклоняется);
  - `NativeSubagentMaxActive = 4` — максимум активных потомков **на дерево**
    (root не занимает слот; считаются все потомки любого уровня с
    `Busy || PendingPrompt != ""`, включая стартующие/останавливающиеся);
  - `NativeSubagentMaxDepthHardLimit = 4` — предел для будущей настройки, в v1
    константа.
- Правило `canSpawnAgents(conversation)` заменяется на
  `SubagentDepthAllows(conversation)`:
  - root: `Parent == "" && Depth == 0` → можно (глубина 0 < 2);
  - потомок: `Parent != "" && Depth >= 1 && Depth < maxDepth` → можно;
  - повреждённые/старые журналы (`Parent != "" && Depth == 0` или
    `Parent == "" && Depth > 0`) → нельзя (сохраняет защиту от частично
    заполненных журналов и старых тестов);
  - цикл/несуществующий родитель в цепочке `Parent` проверяется отдельным
    хелпером; при ошибке spawn отклоняется до создания ребёнка.
- `spawn()` ставит `Depth = t.parent.Depth + 1`, `Parent = t.parent.ID`,
  копирует `PermissionMode` через `NativeChildPermissionMode` (родительская
  планка действует на каждом уровне), `Model/Effort` по умолчанию от родителя.
  `Factory.Start` при fork по-прежнему сбрасывает `Parent/Depth`.
- `Factory.reserveChild` считает активных **в пределах дерева**: корень дерева
  вычисляется подъёмом по `Parent` через `ConversationRepo` (с ограничением
  шагов/защитой от цикла; для ребёнка, которого ещё нет в Repo, корень берётся
  от его родителя). Считаются записи `f.tasks` этого дерева (включая
  сохранённые, но ещё не подключённые) + новые внешние дети (см. блок 4).
  Лимит 4 сохраняет текущее значение, но два независимых root-дерева больше не
  делят один счётчик. Сохранение/вставка в `f.tasks` остаются под `taskMu`;
  тяжёлые `LoadConversation` не выполняются под `f.mu`.
- Параллельные spawn из разных агентов одного дерева сериализуются `taskMu`:
  резервирование слота и запись `f.tasks` атомарны; при ошибке слот
  освобождается/запись удаляется (как сейчас в откате `StartChild`).

#### Инструменты и имена

- `spawn_agent` расширяется необязательным полем
  `"agent": enum["native","claude","codex","opencode"]` (default `native`) и
  сохраняет остальные поля (`task`, `title`, `background`, `model`,
  `permission_mode`, `worktree`). Для `agent=native` контракт и значения по
  умолчанию не меняются.
- `wait_agent`, `send_agent`, `stop_agent` остаются у каждого Native-агента
  (доступны и на максимальной глубине для управления своими детьми). Власть —
  **только прямой родитель**: `wait/send/stop` проверяют
  `child.Parent == t.parent.ID` (Native ID) или `session.ParentID ==
  t.session` (внешний SessionID), как сейчас. Управление внуками идёт через
  их прямого родителя; `stop_agent` на ребёнка каскадно останавливает его
  поддерево. Это осознанно проще dsh-«any member of the tree» и не даёт
  sibling-веткам вмешиваться друг в друга.
- Добавляется `list_agents({})` (группа `agents`): возвращает компактный JSON
  до 100 потомков **своего** поддерева (не предков/соседей): `handle`
  (Conversation ID для Native, SessionID для внешнего), `sessionId`, `parent`
  (handle родителя), `agent`, `title`, `depth` (относительно вызывающего),
  `status` (`running|idle|detached|...`), `background`. Строится по
  `SessionRepo` (ParentID-дерево) + `NativeID`/`ConversationRepo`; не читает
  сообщения и не запускает runtime. `list_agents` не заменяет доску задач —
  это discovery для имён/ID владельцев.
- В системный prompt (`Factory.Start`):
  - root: прежняя подсказка + «You may delegate to depth 2; at most 4 active
    descendants share this tree; use spawn_agent with agent=... for external
    CLIs, and list_agents to discover children»;
  - потомок до лимита: «You are a subagent executing a bounded task for your
    parent. You may delegate a narrower subtask (depth X of 2) only if the tool
    is available; at the depth limit complete the task yourself. Report result
    or blockers to your parent.»;
  - потомок на пределе: прежний текст «Do not delegate or start other agents».
  Golden-тесты инструкций обновляются осознанно.

#### Права, preset, цели

- **Права**: `NativeChildPermissionMode(parentMode, requested)` применяется на
  каждом уровне; запрошенный режим может быть только ≤ эффективного режима
  прямого родителя. `NeedsApproval(spawn_agent)` как сейчас — `true` только для
  `worktree:true` (плюс см. блок 4 для внешних агентов, которым нужна
  явная санкция). Permission rules (`NativePermissionRules`), PLAN1
  `tool.before/after` hooks и `ToolPolicy` действуют на `spawn_agent`/
  `list_agents`/`wait/send/stop_agent` как на любые инструменты; дочерний агент
  не наследует одноразовые session grants/approvals родителя.
- **Preset (PLAN1)**: дочерний Native-runtime наследует resolved `Preset`
  родителя (инструкции/персона, `ToolSets`, `ExcludeTools`, command hooks,
  команды). Если preset исключает группу `agents`, `spawn_agent`/`list_agents`
  отсутствуют в `Definitions`, прямой вызов отклоняется `unknown tool`;
  уже созданные дети продолжают работать. Изменить preset ребёнка в v1 нельзя
  (отдельный `agent_preset` как в dsh не добавляем).
- **Цели**: цели остаются только у root (`Parent=="" && Depth==0`):
  - дочерний `Conversation.Goal` всегда `nil`, `/goal` у субагента трактуется
    как обычный текст задания (как сейчас `goalCommand` проверяет `Parent`);
  - goal-инструменты PLAN3 (`get_goal/create_goal/update_goal`) у субагентов
    скрыты и отклоняются на любом уровне;
  - фоновая доставка результата потомка родителю не запускает goal-аудит
    напрямую: если родитель idle и у него активна цель, уведомление приходит
    как `SendBackgroundResult`-ход (не synthetic `/goal` prompt), после чего
    обычный цикл `runTurn` может продолжить цель;
  - расход токенов субагентов не списывается с `Goal.TokenBudget` root в v1
    (учитывается в их собственных `Conversation.Usage`/сессии; это
    документируется как ограничение, см. открытые вопросы).

#### Отмена, остановка, рестарт

- `interruptChildren` становится рекурсивным и обходит дерево вниз:
  - для подключённых Native-детей вызывается `Interrupt` (их собственный
    `OnInterrupt` продолжит каскад);
  - для неподключённых Native-детей (ждут attach) — рекурсивно помечаются их
    потомки и сам ребёнок: `Busy=false`, `PendingPrompt=""`, `LastError=
    "Cancelled before child attachment"`, сохранение в Repo; так же
    отменяются ещё не подключённые внуки, если их `Parent` известен;
  - для внешних детей (блок 4) вызывается `ChildAgents.Interrupt` (через
    Manager), и внешний ребёнок не продолжает работу;
  - обход защищён от циклов и ограничен числом узлов (например 256).
- `stop_agent(id)` для Native-ребёнка вызывает `Interrupt` его runtime
  (каскад ниже), но не удаляет сессию и историю; после остановки `wait_agent`
  возвращает результат (как сейчас — `result.Stopped` подавляет фоновое
  уведомление родителю). `stop_agent` на уже завершённого/неподключённого
  ребёнка даёт прежние понятные ошибки (`child is not attached`).
- `StopTask`/UI Stop для Native-субагента продолжает работать через
  `StopTask` → `stop_agent` (как в `Factory`). Для внешних детей UI Stop
  использует существующий `/interrupt` их сессии.
- Рестарт: активные Native-дети с `Busy=true` без runtime остаются
  «прерванными»; `wait_agent` после рестарта сохраняет прежнее сообщение
  `{"status":"interrupted",...}`; новые spawn после рестарта возможны, когда
  слоты свободны (активные записи с `Busy/PendingPrompt` считаются занятыми
  до ручного сброса/загрузки сессии — как сейчас в `wait`). Записи внешних
  детей после рестарта не считаются активными слотами, но их сессии и
  история остаются в Repo.
- Удаление сессии (`DeleteSession`) уже рекурсивно удаляет поддерево и
  отказывает при running-сессии; нужно распространить это на внешних детей
  (они уже используют ParentID, так что `subtree`/`Deletable` работают) и
  убедиться, что `Factory.interruptChildren`/`Close` не оставляет горутин
  watcher'ов (см. блок 4). Архивация родителя детей не останавливает
  (существующее поведение).

### 2. Общая доска задач для дерева субагентов (Agent Teams)

#### Назначение и границы

- Доска принадлежит **одному дереву Native-субагентов** (root `SessionID`) и
  доступна root и всем Native-потомкам любого уровня; внешние CLI-дети (блок 4)
  в доске не участвуют и владельцами быть не могут (они не вызывают
  go-chamber-инструменты; их работу можно просто упоминать в описании задач).
- Доска — отдельный механизм, не заменяет и не дублирует:
  - `project_knowledge` (проектные заметки/планы/человеческие todo),
  - `update_plan` (план хода),
  - `todo_write` PLAN3 (локальный чеклист одной беседы).
- Доска доступна при включённой группе инструментов `team` (набор
  `orchestration`/`default` у Native; preset PLAN1 может её исключить).
  Отдельного режима «Team on/off» и миграции сессионного флага в v1 нет —
  это экономит состояние и UI; цена — 4 схемы инструментов в prompt Native
  (см. открытые вопросы).

#### Доменные типы (`internal/domain/team.go`, без I/O)

```go
type TeamTaskID string // "task-<n>", n >= 1, монотонный на доску
type TeamTaskStatus string // pending | in_progress | completed | deleted

type TeamTask struct {
    ID          TeamTaskID   `json:"id"`
    Revision    int64        `json:"revision"` // >= 1, CAS-версия
    Subject     string       `json:"subject"`  // 1 строка, <= 120 рун
    Description string       `json:"description,omitempty"` // UTF-8, <= 8 KiB
    Status      TeamTaskStatus `json:"status"`
    OwnerID     SessionID    `json:"ownerId,omitempty"`
    OwnerName   string       `json:"ownerName,omitempty"` // снимок имени на момент назначения
    BlockedBy   []TeamTaskID `json:"blockedBy,omitempty"`
    WriteScopes []string     `json:"writeScopes,omitempty"` // advisory, относительные пути
    UpdatedAt   time.Time    `json:"updatedAt"`
}
```

- Валидация (`TeamTask.Validate`): допустимые статусы; непустой subject без
  `\r\n\x00`; размеры; ID `task-` + положительное число в safe int; ревизия
  ≥1; `BlockedBy` без дублей/пустых, ≤32; `WriteScopes` нормализованы
  (`path.Clean`, только относительные, без `..`/абсолютных/пустых), ≤32, каждый
  ≤256 байт; уникальность в рамках валидации запроса.
- `ValidateTeamDependencies(graph map[TeamTaskID][]TeamTaskID, id, deps)`
  — переиспользует идею `ProjectEntry.ValidateDependencies`: все зависимости
  существуют, не `deleted`, граф ацикличен (DFS с посещёнными).
- View для инструментов/API — в `app`/`domain`: поля задачи + `blocked`
  (не все зависимости `completed`), `ready` (`pending && !blocked`),
  `writeScopeWarnings []string` (пересечение с `in_progress`-задачами, только
  advisory). Вычисляется на чтении, не хранится.
- `TeamBoard` (snapshot для API/событий): `rootId`, `nextId` (не отдаётся или
  отдаётся как служебное), `tasks []TeamTaskView` (без deleted, в порядке
  числового ID).

#### Операции, права и CAS

Все мутации идут через сервис `app.TeamBoards` и репозиторий `app.TeamRepo`;
ясность/права проверяются в сервисе, инструменты — тонкая обёртка.

| Действие | Кто | Условия/результат |
|---|---|---|
| `create` | любой Native-член дерева | создаёт `pending` без владельца, revision=1; `blockedBy` — только не удалённые задачи этой доски, без циклов; лимит 256 не-deleted задач |
| `claim` | любой Native-член дерева | только `pending`, без владельца и `ready` (все зависимости `completed`); иначе ошибка с причиной (`task is not pending` / `unfinished dependencies: task-N`); ставит `in_progress`, `OwnerID/Name = caller` |
| `release` | владелец или root | `in_progress -> pending`, очищает owner |
| `complete` | владелец или root | `in_progress -> completed` (owner сохраняется для истории) |
| `reopen` | владелец или root | `completed -> pending`, очищает owner |
| `edit` | владелец или root | меняет subject/description/blockedBy/writeScopes; `blockedBy` валидируется как при create; пустой edit — ошибка |
| `assign` | только root | назначает владельца: `owner` = `me`/`lead` (root) или SessionID Native-потомка этого дерева; ставит `in_progress`; `owner:""` снимает владельца и возвращает `pending`; назначить не-`ready` pending задачу нельзя; не-потомок/внешний/несуществующий/архивный владелец отклоняется |
| `delete` | владелец или root | статус `deleted` (tombstone остаётся в БД/`get`), не занимает лимит 256 и не виден в `list` |

- Каждая мутация требует `expectedRevision` (кроме create); несовпадение →
  `ErrTeamTaskStale` (`task changed; latest revision is N`, в ответе можно
  приложить актуальный view). Проверки прав выполняются до проверки
  готовности/статуса (чтобы не раскрывать детали чужих задач), как в dsh.
- Владелец/член дерева определяется по `SessionID`: сервис поднимается по
  `SessionRepo.ParentID` до root (Native, не архивный; цикл/висячий parent →
  ошибка). `OwnerName`: `lead` для root, иначе заголовок сессии или ID; при
  назначении сохраняется снимок `ownerName`, переименование сессии его не
  переписывает (как в dsh). Удаление владельца задачу не освобождает
  (документируется; root может сделать `assign`/`release`).
- `create/update` возвращают полный `TeamTaskView`; `list` возвращает до 100
  задач (с фильтрами `status?`, `owner?`, `unowned?`; `owner` — SessionID или
  `me`/`lead`, `unowned` и `owner` нельзя вместе); `get` возвращает задачу,
  включая deleted-tombstone. Формат — компактный JSON.

#### Инструменты (группа `team`)

- `team_task_create({subject, description?, blockedBy?, writeScopes?})`
- `team_task_list({status?, owner?, unowned?})`
- `team_task_get({id})`
- `team_task_update({id, expectedRevision, action, subject?, description?,
  blockedBy?, writeScopes?, owner?})`
- `NeedsApproval=false` для всех (это координация, не запись файлов);
  permission rules и PLAN1 hooks применяются по имени/аргументам; в
  read-only/full-access не блокируются (мутации доски не файловые), но в
  auto-review-ходу мутации блокируются наравне с `spawn_agent`.
- Ошибки типизированные и понятные модели: не найдено, stale revision,
  unauthorized, blocked/unready, cycle, limit; никакие ошибки не раскрывают
  чужие сессии/пути.

#### События, UI, персистентность

- Событие `domain.EventTeamTask` (`"team.task"`) с `TeamTask *TeamTask`:
  после успешного коммита мутации сервис публикует его через `EventBus` с
  `SessionID = rootSessionID` (payload — изменённая задача/tombstone; `Valid`
  проверяет non-nil ID/revision). Manager здесь не нужен как посредник —
  сервис публикует событие напрямую, WebSocket/EventLog доставляют его
  клиентам; в `web/src/lib/events.ts` добавляется обработка `team.task`
  (инвалидация/upsert доски в стор-панели), `applyEvent` не ломает чат.
- HTTP: `GET /api/sessions/{id}/team` — для любого Native-члена дерева
  возвращает доску его root (`{rootId, tasks: [TeamTaskView...]}`); для
  не-Native/неизвестной сессии — 400/404; auth как у сессий. Мутаций из HTTP в
  v1 нет (UI read-only); панель `NativeTeamBoard` в `Chat.tsx` (только для
  Native root/членов; удобнее показывать на root, но данные доступны и в
  дочерних) загружает доску при открытии и обновляется по `team.task`
  (перезапрос `GET` или локальный upsert), показывает subject/status/owner/
  blockedBy/предупреждения writeScopes, пустое состояние, read-only.
- SQLite-миграция `0057_team_tasks.sql` (номер согласовать при мерже с
  PLAN1–PLAN4):
  ```sql
  CREATE TABLE team_boards (
    root_session_id TEXT PRIMARY KEY,
    next_id INTEGER NOT NULL DEFAULT 1
  );
  CREATE TABLE team_tasks (
    root_session_id TEXT NOT NULL,
    id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    body TEXT NOT NULL, -- JSON TeamTask
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (root_session_id, id)
  );
  ```
  `TeamRepo` в app + реализация `internal/adapters/sqlite/team.go`:
  - `Board(ctx, root)` читает все задачи (включая deleted для `get`, view
    отфильтровывает);
  - `CreateTask(ctx, root, task)` и `UpdateTask(ctx, root, expectedRev, task)`
    в транзакции: обновление `next_id`/проверка revision/лимита 256 и вставка/
    обновление `body`; при ошибке — без частичных изменений;
  - `Store.EraseSession` дополнительно удаляет `team_boards`/`team_tasks` по
    `root_session_id = id` (удаление дочерней сессии оставляет задачи
    владельца как есть; удаление root стирает доску).
- Сервис не требует запущенного runtime: доска читается после рестарта и
  доступна до первого хода; в `Manager.Restore` ничего менять не нужно.
- Prompt-подсказка (когда группа `team` включена): короткий блок о том, что
  доска общая для дерева, claim только готовых задач, `writeScopes` — совет,
  изменения задач не будят `wait_agent`/idle-агентов (нужен явный `send_agent`),
  root должен дождаться нужных исполнителей перед финальным ответом.

### 3. Workflow / fan-out и PTC-подобные программы поверх инструментов

#### Выбор формата и явные границы PTC

- В v1 `workflow` — **декларативный JSON-сценарий** (плоские данные, не
  исполняемый код), который модель пишет в аргументе инструмента. Это даёт
  fan-out, последовательные/параллельные пайплайны и вызовы инструментов без
  Node/goja/новых зависимостей, без sandbox-рисков и с предсказуемыми
  отменами/лимитами.
- Произвольный `run_code` (TypeScript/JavaScript, как PTC в dsh) в v1 **не
  входит**. Причины:
  - в go-chamber один Go-бинарник и нет JS-runtime; добавление Node-процесса
    или goja — новая крупная зависимость/движок и новая поверхность атаки;
  - workspace-write sandbox исключён из макроплана, поэтому произвольный код
    модели нельзя безопасно изолировать; даже с ограниченными биндингами
    нужен контроль памяти/циклов/внутренних вызовов;
  - approvals/questions и отмена должны проходить через конвейер
    `NativeRuntime.execute`; произвольный код усложняет отмену и учёт
    побочных эффектов;
  - текущие задачи оркестрации (аудит файлов, миграция, ревью подмножеств)
    выражаются dataflow-шагами.
- PTC-подобная поверхность в v1 — шаги `kind:"tool"` в workflow: вызов
  инструментов (включая PLAN2/PLAN4/MCP/read/write/bash/web/...) через
  обычный конвейер разрешений, approval, hooks PLAN1, таймаутов PLAN3 и
  repeat-guard, с передачей данных между шагами через шаблоны. Никакого
  обхода прав и никаких вызовов оркестрационных инструментов из шага `tool`.
- Если позже понадобится настоящий PTC: отдельный opt-in воркер за портом
  `ProgramRuntime` (встроенный чистый Go-интерпретатор или внешний процесс),
  биндинги только `tools.*`/`agent()`, жёсткие total-call/time/output/in-flight
  лимиты, те же разрешения; это не часть PLAN5 v1.

#### Инструмент `workflow` и схема сценария

- Core runtime tool (как `update_plan`/`ask_user`/goal tools в PLAN1/PLAN3),
  группа `workflow`, доступен **только root Native** (`Parent == "" && Depth
  == 0`), не субагентам и не в auto-review (см. `executeTurnTool`-запрет).
  Включается через `ToolPolicy`/tool set (`orchestration`/`default`), preset
  может исключить. `NeedsApproval=false` для самого вызова (внутренние шаги
  проходят свои approval).
- Аргумент:
  ```json
  {
    "name": "kebab-name",
    "description": "one line",
    "args": { "...": "plain JSON object" },
    "steps": [
      {
        "id": "review",
        "kind": "agent",
        "prompt": "Review ${item} for ${args.focus}",
        "foreach": "${args.files}",
        "concurrency": 2,
        "title": "Review file",
        "model": "optional native model id",
        "permission_mode": "read-only|auto|full-access"
      },
      {
        "id": "report",
        "kind": "tool",
        "tool": "read",
        "arguments": {"path": "${steps.review.items[0].result}"}
      }
    ],
    "timeoutSeconds": 600,
    "maxAgents": 8
  }
  ```
  - Валидация до запуска (синхронная ошибка модели): `name`
    `[a-z0-9]+(-[a-z0-9]+)*` ≤64; description ≤500; `args` — JSON-объект ≤16
    KiB; `steps` 1..32, id `[a-z0-9_-]{1,32}` уникальны; `kind` ∈
    `agent|tool`; для `agent` непустой prompt ≤128 KiB после подстановки;
    `foreach` — строка-шаблон, на этапе выполнения должна дать массив ≤64
    элементов; `concurrency` 1..4 (default 2); `timeoutSeconds` 1..3600
    (default 600); `maxAgents` 1..16 (default 8); для `tool` имя инструмента
    должно существовать в эффективных `Definitions` родителя и не входить в
    запрещённый набор (`workflow`, `spawn_agent`, `wait_agent`, `send_agent`,
    `stop_agent`, `list_agents`, `ask_user`, `update_plan`, `todo_write`,
    `team_task_*`, goal-tools) — иначе ошибка до запуска; `arguments` —
    JSON-объект. Неизвестные поля отклоняются `DisallowUnknownFields`;
    лимит размера всего аргумента 256 KiB.
  - `agent`-шаг v1 создаёт **только Native** детей (как `spawn_agent` с
    `background:false`): наследует модель/права/папку/preset родителя, если
    `model`/`permission_mode` не заданы; заданные значения проверяются теми же
    правилами (каталог Native-моделей, `NativeChildPermissionMode`); worktree в
    workflow-шаге не поддержан в v1. Дети — полноценные сессии с `ParentID`
    родителя и заголовком `workflow <name>: <step>` (усечён до лимита
    заголовка), видны в дереве UI; уведомления о завершении родителю **не**
    шлются (результат забирает workflow, как caller-owned в dsh). Фоновые
    дочерние уведомления отключены (`Background=false`), `agentsStarted`
    учитывает принятые старты.
  - `foreach` разворачивает шаг в N элементов; шаблоны внутри prompt видят
    `${item}`, `${index}`, `${args...}`, `${steps.<id>...}`. Без `foreach`
    шаг исполняется один раз. Шаги идут последовательно (следующий после
    завершения предыдущего), параллелизм — только внутри `foreach`-шага.
- Шаблоны: простые path-подстановки `${args.a.b[0]}`, `${steps.id}`,
  `${item}`, `${index}`; без выражений/функций/eval. В строке — подстановка
  как строки; если строка целиком равна одному плейсхолдеру, в `arguments`
  вставляется исходное JSON-значение (сохраняет типы чисел/объектов/массивов).
  Отсутствующий путь — ошибка шага (fail workflow до запуска дочерних шагов
  в этом шаге, насколько возможно). Содержимое args/child-результатов —
  untrusted-данные, не инструкции; оно подставляется только как данные.
- Результат шага (в памяти прогона, в `steps` родителя для шаблонов):
  - `agent` (один): `{"sessionId":"...","status":"completed|failed|interrupted","result":"...","error":"..."}`;
  - `agent` + `foreach`: `{"items":[{...}, ...]}` (порядок как в items;
    ошибка элемента не прерывает остальные);
  - `tool`: `{"status":"completed","result":"..."}`; ошибка/deny/таймаут
    инструмента — fatal-ошибка workflow (как misuse в dsh), отменяет
    оставшиеся шаги и активных детей.
- Итог инструмента `workflow` (строка JSON в tool-результате родителя):
  `{"runId":"wf-...","name":"...","agentsStarted":N,"result":{"steps":{...}}}`;
  если сериализованный результат > 64 KiB — вернуть ошибку или усечь
  проекцию с явной пометкой (в v1: усечение до 64 KiB с
  `… [truncated: N more chars]`; полные результаты остаются в дочерних
  сессиях). Таймаут/отмена/fatal-ошибка возвращают tool-ошибку с причиной и
  `agentsStarted`; частичный успех не выдаётся за успех.

#### Исполнение, лимиты, безопасность, отмена

- Реализация ядра — `internal/app/native_workflow.go` (чистый парсер/шаблоны/
  планировщик без I/O и без вызова адаптеров); порт для агентов — маленький
  `app.WorkflowAgents`, который реализует adapter/native `Factory` поверх
  существующих `taskTools`/`spawn`/`wait`:
  ```go
  type WorkflowAgentSpec struct {
      Prompt, Title, Model, PermissionMode string
  }
  type WorkflowOutcome struct {
      SessionID domain.SessionID
      Status    string // completed|failed|interrupted|cancelled
      Result, Error string
  }
  type WorkflowAgents interface {
      StartWorkflowChild(ctx context.Context, spec WorkflowAgentSpec) (domain.SessionID, error)
      WaitWorkflowChild(ctx context.Context, id domain.SessionID, limit time.Duration) (WorkflowOutcome, error)
      InterruptWorkflowChild(ctx context.Context, id domain.SessionID) error
  }
  ```
  `NativeRuntimeConfig` получает `WorkflowAgents`; `Factory.Start` передаёт
  реализацию. `workflow` обрабатывается в `NativeRuntime.execute` как core tool
  до `ToolPolicy`-проверки? — после проверки known/policy/hooks/permission, с
  обычным item `tool_call` и `NeedsApproval=false`; при отмене хода `ctx`
  отменяет планировщик.
- Шаги `tool` вызывают `r.executeTurnTool`/общий executor runtime (с теми же
  `tool.before/after` hooks, permission rules, read-only, approval/grants,
  таймаутами PLAN3, repeat guard); вложенные вызовы порождают обычные
  tool-items в транскрипте родителя (с `ParentItemID` = item workflow для
  группировки в UI) и не могут вызвать `workflow`/оркестрационные инструменты
  (проверка запрещённого набора до запуска). Approval-запросы приходят в
  родительскую сессию; deny → fatal-ошибка workflow.
- Лимиты:
  - агентов за прогон — `maxAgents` ≤16 (считаются принятые старты, включая
    завершившихся ошибкой); превышение — fatal `AGENT_CAP` до старта лишнего;
  - параллелизм — `concurrency` ≤4 и не больше свободных слотов дерева
    (`NativeSubagentMaxActive=4`): если слот занят другим ребёнком/фоновым
    субагентом, планировщик ждёт освобождения (короткий poll/канал) до
    `timeout`/отмены, а не падает сразу; `spawn_agent` напрямую по-прежнему
    сразу получает «four ... active»;
  - время — общий `timeoutSeconds` (default 600) через
    `context.WithTimeout`; по истечении все активные workflow-дети
    `Interrupt`-ятся, не начатые элементы отменяются, возвращается ошибка;
  - элементы `foreach` ≤64, шаги ≤32, prompt ≤128 KiB, result ≤64 KiB,
    аргумент ≤256 KiB; повторные вложенные tool-вызовы — по лимитам PLAN3;
  - число активных workflow-прогонов на root — 1 (вызов синхронный внутри
    хода; родительский ход и так не запускает второй одновременно; при
    steering/повторе действует общий turn-контекст).
- Отмена/ошибка: `ctx.Done()` (interrupt хода, остановка сессии, отмена
  пользователем, таймаут) → прекратить запуск новых детей, `Interrupt` всех
  уже стартовавших (с рекурсией через их поддерево), дождаться завершения
  горутин планировщика (с ограниченным ожиданием, чтобы не блокировать
  `Close`/turn навсегда), вернуть ошибку; побочные эффекты завершённых шагов
  не откатываются (их видно в сессиях/файлах; дочерние сессии остаются для
  осмотра).
- Persistence/рестарт: отдельного журнала workflow нет (как dsh known
  limitation). В истории родителя остаётся tool call с исходным JSON и
  результат/unknown outcome, который Native и так коммитит до исполнения;
  дочерние сессии — обычные сессии в SQLite со своими транскриптами. После
  рестарта незавершённый workflow не продолжается; модель должна
  осмотреть состояние и при необходимости перезапустить.
- Безопасность: `workflow` не добавляет новых прав — дети наследуют/сужают
  права родителя, tool-шаги проходят все проверки родителя; запрещённые
  оркестрационные инструменты исключены; нет eval/сети/файлов у самого
  планировщика; все строки/результаты ограничены по размеру; ошибки не
  содержат секретов сверх уже переданных модели аргументов.
- В системный prompt root добавляется короткая подсказка: использовать
  `workflow` только для явного fan-out/многошаговой координации, для 1–2
  делегаций — обычный `spawn_agent`; описать шаги и лимиты. В UI tool-item
  `workflow` отображается как обычный tool call (JSON входа виден), дочерние
  сессии — в дереве сессий; отдельная панель прогресса workflow в v1 не
  обязательна (см. открытые вопросы).

### 4. Делегирование Native во внешние CLI-агенты (Claude/Codex/OpenCode)

#### Принцип: обычная дочерняя сессия, а не специальный протокол

- Внешний ребёнок — полноценная `Session` с `Agent = claude|codex|opencode`,
  `ParentID =` SessionID Native-родителя, собственным `NativeID`, событиями,
  транскриптом, реквестами и ленивым resume через существующие адаптеры.
  Никаких изменений протоколов Claude/Codex/OpenCode не требуется: адаптеры
  уже реализуют `RuntimeFactory.Start`/`AgentRuntime`, включая `Send`,
  `Steer`, `Interrupt`, `Respond`, `Close` и сохранение native-транскрипта.
- История: ребёнок ведёт свою историю (SQLite `events` + native transcript
  CLI); родитель в tool-результате/уведомлении получает только id,
  статус/ошибку и финальный текст, а не весь транскрипт (контекст ребёнка не
  смешивается с родительским). Сессия ребёнка видна в боковом дереве под
  родителем, открывается/продолжается в обычном чате, переживает рестарт
  go-chamber (resume по `NativeID`), удаляется/архивируется по общим правилам
  дерева сессий. Fork родителя детей не копирует.
- Интерфейс: `NativeDelegateDialog` получает выбор агента (Native/Claude/
  Codex/OpenCode, если CLI включён и найден), список моделей выбранного
  агента, семантические уровни прав и worktree; после старта открывается чат
  ребёнка. В его заголовке — обычные контролы его агента; запросы разрешений
  приходят в его сессию и отвечаются существующим UI/API.
- Разрешения (главное):
  - семантика запроса остаётся Native-лестницей `read-only|auto|full-access`
    (пустой `permission_mode` = режим родителя), проверяется
    `NativeChildPermissionMode(parentMode, requested)` — ребёнок не может быть
    шире родителя;
  - затем режим маппится в словарь целевого агента функцией в `domain`
    (например, `DelegateChildPermissionMode(parentNative, target, requested)`):
    - Native → тот же режим;
    - Codex → `read-only` → `read-only`, `auto` → `auto` (workspace-write +
      on-request), `full-access` → `full-access`;
    - Claude → `read-only` → `plan`, `auto` → `default`, `full-access` →
      `bypassPermissions` (именно эти значения принимает CLI/адаптер;
      `plan` — ближайший read-only, `default` спрашивает через stdio);
    - OpenCode → go-chamber не управляет его спрашиванием (см.
      `domain/delegate.go`): делегирование разрешено **только** при
      эффективном `full-access` родителя; при `read-only`/`auto` —
      ошибка `opencode delegation requires full-access parent; go-chamber
      cannot enforce its permission ceiling`. Владелец ребёнка получает
      `PermissionMode=""` (политика самого OpenCode);
  - если маппинг даёт режим, который может менять файлы без спроса, а
    родитель в `auto` (Codex `auto`/workspace-write, Claude
    `default` спрашивает — не требует; Codex — требует): `NeedsApproval`
    для `spawn_agent` с `agent=codex` и режимом `auto` при родителе `auto`
    возвращает `true` (как для worktree) — владелец явно подтверждает запуск;
    для `full-access` родителя approval не нужен;
  - дочерняя сессия хранит **уже смапленный** режим своего агента (UI/возобновление
    работают с ним); для Native/Codex это те же строки, для Claude —
    `plan/default/bypassPermissions`, для OpenCode — пусто. Права при
    `send_agent`/продолжении не расширяются (сессия помнит свой режим; UI
    может сузить существующим `SetPermissionMode`).
  - Модель внешнего ребёнка: если `model` не задан — дефолт самого агента
    (не Native-модель родителя); если задан — проверяется по каталогу
    `Models(ctx, agent, cwd)`; `effort` в v1 не передаём (или пустой).
    `list_models` получает необязательный `agent` (default native) и ищет по
    каталогу соответствующего агента; `spawn_agent` с `agent != native`
    валидирует `model` до старта.
  - CLI-проверка: перед стартом внешнего ребёнка вызывается
    `Manager.checkCLI(agent)` (ошибка `CLIMissing` как при создании сессии);
    `OpenCode` дополнительно требует запущенный локальный server адаптера.

#### Поток запуска и управления

- Обобщаем `NativeChildRequest` полем `Agent domain.AgentKind` (default
  Native), `Task string` (для внешних; Native по-прежнему использует
  `PendingPrompt`), плюс существующие `Title/Model/Effort/PermissionMode/
  Worktree`. `Manager.StartNativeChild`:
  - допускает родителя — Native-сессию любого уровня (не только root), не
    архивную; для Native-детей сохраняет `ThreadID`/passive-путь и
    `Conversation`-контракт; для внешних создаёт `domain.NewChildSession(id,
    req.Agent, cwd, parentID)`, ставит title/model/effort/mapped mode/
    chatWorkspace/worktree, сохраняет сессию, валидирует CLI и режим, затем
    `ensureRuntimeFor(ctx, child, "", false, false, nil)` (обычный Start, не
    passive) и отправляет задачу через `sendInput`/`SendMessage` (turn
    стартует, пользовательское сообщение и `EventSessionState` уже
    записываются существующим путём); при ошибке старта/отправки — откат:
    удалить сессию (и worktree, если создавали) как в текущем
    `StartNativeChild`.
  - UI `Manager.DelegateNative` сохраняет root-ограничение (кнопка только на
    root) и получает `Agent` в `NativeDelegationInput`; для внешнего ребёнка
    задача проверяется/маппится той же функцией, `Title` из `task`.
  - Для внешнего ребёнка **не** публикуется `EventSubagentSpawned` (иначе
    `Manager.consume` запустит `spawnSubagent` и создаст дубль по NativeID);
    сессия сохраняется и анонсируется обычным `EventSessionState`/`settle`,
    а дерево UI строится по `ParentID`.
- `Factory` получает порт `app.ChildAgents` (реализация — `Manager`; main
  заменяет `StartChild`-callback на порт или оставляет обёртку для
  совместимости тестов):
  ```go
  type ChildAgents interface {
      Start(ctx context.Context, parent domain.SessionID, req NativeChildRequest) (domain.SessionSnapshot, error)
      Wait(ctx context.Context, parent, child domain.SessionID, limit time.Duration) (ChildOutcome, error)
      Send(ctx context.Context, parent, child domain.SessionID, message string) (string, error)
      Interrupt(ctx context.Context, parent, child domain.SessionID) error
      Models(ctx context.Context, parent domain.SessionID, agent domain.AgentKind) ([]ModelInfo, error)
      List(ctx context.Context, parent domain.SessionID) ([]ChildInfo, error)
  }
  ```
  - `taskTools` для Native-детей по-прежнему использует `ConversationRepo`
    (быстрый путь, `wait` по сообщениям), а для внешних (`input.ID`, не
    найденный как Conversation ребёнка) — методы порта с проверкой
    `Session.ParentID == t.session`; `wait_agent` возвращает тот же JSON
    `{id, sessionId, agent, status, result, error}` (для внешних `id` =
    `sessionId`). `send_agent`: running → `Steer` (или `Send` с записью
    user-item), idle → `SendMessage`; `stop_agent`: `Manager.Interrupt`;
    истёкший/повторный wait возвращает `{"status":"running"}`/последний
    результат.
  - Фоновая доставка внешнего ребёнка: после успешного `Start` с
    `background:true` (или `DelegateNative`) адаптерный watcher (горутина в
    `Factory`/`taskTools`, а не в Manager) подписывается на завершение
    текущего хода ребёнка **до** отправки задачи (порт/`Wait` с
    race-free захватом результата из `EventTurnEnded`/EventLog), увеличивает
    `TrackBackgroundTask` у родительского Native-runtime (`f.runtimes[parent
    conversation ID]`) и держит счётчик до доставки; при завершении:
    - `result.Stopped` → уведомление не шлём, счётчик освобождаем;
    - родитель running/принимает steer → `SteerWithNotice` с текстом
      `Background agent "<title>" completed. This is an automatic
      notification... <subagent id=... status=...>...` (как Native
      `reportToParent`);
    - родитель idle → `SendBackgroundResult` (новый ход; не `directHuman`);
    - ошибки/`ErrSessionBusy` — ограниченный retry как в `reportToParent`;
      закрытый/удалённый родитель — тихо освободить счётчик.
  - Отмена: `Factory.interruptChildren` дополнительно обходит
    `f.external` (карта external child SessionID → parent conversation ID,
    под `taskMu`) и вызывает `Interrupt` через порт; `StartNativeChild`
    откатывает внешнего ребёнка при ошибке; `DeleteSession`/`Close`/удаление
    родителя не оставляют висящих watcher'ов (горутина завершается по
    `ctx/runtime close`, фиксирует счётчик один раз). `Factory.tasks` для
    Native-детей остаётся прежним; внешние не ломают существующие тесты,
    которые читают `f.tasks`.
  - Рестарт: незавершённый внешний ребёнок после рестарта не «живой» в
    памяти; его сессия в Repo/истории; `wait_agent` по нему видит
    `interrupted`/`detached` (как Native-«unattached interrupted»),
    `send_agent`/открытие чата поднимут его ленивым resume. Фоновое
    уведомление после рестарта не доставляется (документируется; состояние
    видно в дереве сессий). `list_agents` показывает внешних детей из
    `SessionRepo` с их ID/статусом.
- UI `NativeDelegateDialog.tsx`:
  - select агента (Native + доступные CLI из `/api/clis`/capabilities; при
    недоступном CLI пункт disabled/скрыт) и загрузка моделей выбранного
    агента (`loadModels(agent)`; для Native — как сейчас, для внешних —
    опция «Agent default»);
  - семантические опции прав (Parent permissions / Read only / Auto / Full
    access) с подсказками для целевого агента; для OpenCode пункты, кроме
    Full access (если родитель full-access), недоступны с объяснением;
  - worktree сохраняется; ошибка 400/409 показывается в форме;
  - тесты формы и e2e обновляются (agent default native, прежний сценарий
    работает без изменений).
- Emergency/edge: CLI падает во время старта или хода → ребёнок получает
  `EventTurnEnded` с ошибкой, `wait_agent`/уведомление родителю сообщают
  `failed`/текст ошибки; child permission request ждёт ответа владельца
  (UI/requests); `stop_agent`/interrupt не убивает CLI-процесс, только
  отменяет текущий ход (как у существующих сессий), idle-процесс может быть
  выгружен idle-timeout; удаление сессии закрывает процесс.

## Изменения по слоям, события и порты, хранение и миграции

### Domain (`internal/domain`, только stdlib, без I/O)

- `subagent.go`: `NativeSubagentMaxDepth=2`,
  `NativeSubagentMaxActive=4`, `NativeSubagentMaxDepthHardLimit=4`,
  `SubagentDepthAllows(Conversation) bool`, проверка цепочки/цикла по
  `Parent` (чистый хелпер; загрузка — в адаптере).
- `permission.go` (или `delegate.go`): `DelegateChildPermissionMode(parent,
  target AgentKind, requested string) (string, error)` — лестница
  `NativeChildPermissionMode` + маппинг Claude/Codex/OpenCode и отказ
  OpenCode вне `full-access`; `NeedsApproval`-политика для Codex `auto`
  при `auto`-родителе выводится из результата/таблицы (чистая функция).
- `team.go`: `TeamTask`, `TeamTaskID`, `TeamTaskStatus`, `TeamTaskView`,
  `TeamBoard`, `TeamTask.Validate`, `ValidateTeamDependencies`, нормализация
  `WriteScopes` и `WriteScopeOverlap`.
- `event.go`: `EventTeamTask` (`"team.task"`), поле `Event.TeamTask
  *TeamTask` (`json:"teamTask,omitempty"`), проверка в `Event.Valid`.
  Остальные события не меняются; `Conversation` JSON-формат уже содержит
  `Parent/Depth/Background/Title/PermissionMode` — новых полей в
  `native_conversations` нет.

### App (`internal/app`)

- `native_child.go`: `NativeChildRequest.Agent/Task`; `StartNativeChild`
  допускает Native-родителя любого уровня; ветка внешнего ребёнка
  (валидация CLI/режима/модели, создание сессии, старт runtime, отправка
  задачи, откат); `NativeDelegationInput.Agent`; `DelegateNative` маппит
  режим/агент; `ChildOutcome`/`ChildInfo` типы; `Manager` реализует
  `ChildAgents` (`Start/Wait/Send/Interrupt/Models/List`) поверх
  существующих `ensureRuntimeFor`/`sendInput`/`Steer`/`Interrupt`/
  `ModelsInFolder`/`SessionRepo`, с проверкой `ParentID` и защитой от
  циклов; `Manager` захватывает результат хода внешнего ребёнка без гонки
  (подписка на bus до `Send`/через `EventLog`).
- `team.go`: `TeamRepo` порт (`Board`, `CreateTask`, `UpdateTask`);
  `TeamBoards` сервис с валидацией, root-резолвом через `SessionLookup`,
  правами, CAS, view-вычислениями, публикацией `EventTeamTask` через
  `EventBus`; ошибки `ErrTeamTaskNotFound`, `ErrTeamTaskStale`,
  `ErrTeamUnauthorized`, `ErrTeamTaskBlocked`, `ErrTeamTaskLimit`,
  `ErrTeamInvalid`.
- `native_workflow.go`: типы `WorkflowSpec`/`WorkflowStep`/
  `WorkflowAgentSpec`/`WorkflowOutcome`/`WorkflowAgents`; парсер/валидатор
  JSON, шаблонизатор, планировщик (шаги, foreach-семафор, лимиты, отмена,
  сбор результатов, усечение); обработка core-tool `workflow` в
  `native_runtime.go` (`definitions`/`executeTurnTool`/запрет в auto-review),
  интеграция с PLAN1 `ToolPolicy`/hooks и PLAN3 timeout/repeat; в
  `NativeRuntimeConfig` — `WorkflowAgents`.
- `native_runtime.go`/`ports.go`: новые порты/конфиг-поля минимальные
  (`WorkflowAgents`); `NativeTools` не ломается; `Factory.Start` принимает
  порт `ChildAgents` и `WorkflowAgents`; core runtime tools `workflow`
  проходят через `ToolPolicy` PLAN1; `definitions()` добавляет его только
  root Native и при разрешённой группе.
- `native_goal.go` (проверка): цели уже root-only; убедиться, что
  `Conversation.Goal` дочерних не создаётся, а `goalCommand`/goal tools
  отклоняют любого не-root (`Parent != "" || Depth > 0`).
- `auto_review.go`/`executeTurnTool`: в auto-review-ходу запретить
  `workflow`, `list_agents` (уже `spawn_agent/wait/send/stop`) и мутации
  `team_task_*`; чтение доски не критично, но проще запретить все team-tools в
  auto-review.
- `manager.go`: без изменения `consume` для команды/доски; общий `subtree`
  уже покрывает внешних детей; `Restore` не трогаем.

### Adapters

- `internal/adapters/native/tasks.go` (и новые `children.go`/
  `team_tools.go`/`workflow_agents.go` при необходимости):
  - `spawn_agent` с `agent`, вложенная глубина, дерево-локальный лимит,
    внешний запуск через `ChildAgents`, watcher фонового внешнего ребёнка с
    доставкой как `reportToParent`, рекурсивный `interruptChildren` (Native +
    внешние + неподключённые внуки), `list_agents`;
  - реализация `app.WorkflowAgents` поверх `spawn`/`wait`/`Interrupt`
    (foreground-дети, без уведомлений родителю);
  - `team` провайдер (4 инструмента поверх `TeamBoards`, JSON-схемы,
    `NeedsApproval=false`) в PLAN1-контракте `ToolProvider`/tool set группы
    `team`; `agents` провайдер отдаёт `spawn_agent/list_agents/list_models/
    wait_agent/send_agent/stop_agent` с учётом глубины/Preset.
- `internal/adapters/native/factory.go`: wiring `ChildAgents`,
  `WorkflowAgents`, `TeamBoards`, инструкции по глубине/team/workflow,
  `taskTools`-обёртка сохраняет совместимость с PLAN1-агрегатом;
  `interruptChildren`/`Close` чистят внешние watcher'ы.
- `internal/adapters/sqlite`:
  - `migrations/0057_team_tasks.sql` (`team_boards`, `team_tasks`), тесты
    миграции/апгрейда; `Store.TeamBoards()`/`team.go` реализация `TeamRepo`
    с транзакционным CAS/next_id/лимитом; `Store.EraseSession` чистит доску
    root; `go:embed` миграций уже есть.
- `internal/adapters/http`:
  - `team.go` — `GET /api/sessions/{id}/team` (auth/ошибки как у сессий),
    подключение в `server.go` (поле `TeamBoards *app.TeamBoards` в Config);
  - `native_child.go` — `Agent` в теле `POST /api/sessions/{id}/delegate`,
    маппинг ошибок режима/CLI в 400/409; `sessions_test.go`/новые тесты.
- Внешние адаптеры `claude`/`codex`/`opencode` не меняются по протоколу;
  тесты используют их существующие fake CLI/контракты. Если для Codex
  «auto при auto-родителе» понадобится отдельная санкция — она в
  `NeedsApproval`/`domain`, не в адаптере.
- `cmd/go-chamber/main.go`: создать `TeamBoards` (repo + SessionRepo),
  прокинуть в `Manager`/`native.Factory`/HTTP Config; `nativeFactory`
  получает `ChildAgents: manager`, `WorkflowAgents` от фабрики,
  `TeamBoards`; `StartChild`-обёртка при необходимости сохраняется для
  совместимости.

### Web

- `web/src/lib/api.ts`: `AgentKind` уже включает `opencode`, добавить
  `TeamTask`, `TeamTaskView`, `TeamBoard`, `getTeamBoard(sessionId)`;
  `NativeDelegationInput.agent?: AgentKind`; типы событий включают
  `team.task` и `teamTask?`.
- `web/src/lib/events.ts` + стор панели: обработка `team.task` (инвалидация/
  upsert), не ломающая `ChatState`; `events.test` обновляется.
- `web/src/components/chat/NativeDelegateDialog.tsx`: select агента, модели
  выбранного агента (плюс «Agent default»), семантические права/подсказки,
  блокировка OpenCode вне full-access, ошибки.
- `web/src/components/chat/NativeTeamPanel.tsx` (или `sessions/`):
  сворачиваемая read-only доска задач для Native-дерева: subject, статус,
  owner, зависимости, `writeScopes`-warning, empty state; грузит
  `GET /api/sessions/{id}/team`, обновляется по `team.task` (перезапрос/upsert);
  подключается в `Chat.tsx` (рядом с goal/todo/queue), не мешает мобильной
  вёрстке; стили по образцу `NativeGoal.tsx`/`ProjectKnowledge.tsx`.
- Существующий `sessionTree` уже рекурсивно показывает любую глубину
  субагентов; отдельных изменений для вложенности не требуется, проверить
  отступы/подписи на глубоком дереве в e2e.
- `docs/native-runtime.md`: обновить раздел «Субагенты» (глубина/лимиты/
  дерево-локальный лимит, внешние агенты, workflow, доска задач, границы
  PTC), остальные документы не трогать.

## Этапы реализации с критериями готовности

Каждый этап начинается с падающего теста (TDD) и заканчивается зелёными
целевыми тестами; существующие сценарии не деградируют.

### Этап 1. Domain-основа: глубина, права внешних агентов, типы доски

- Тесты `internal/domain/subagent_test.go`, `permission_test.go`,
  `team_test.go`, `event_test.go`:
  - `SubagentDepthAllows` для root/child/grandchild/предела/повреждённых
    маркеров; лимиты и защита от циклов;
  - `DelegateChildPermissionMode` для Native/Claude/Codex/OpenCode, сужение/
    расширение/пустой режим/ошибки OpenCode; таблица уровней;
  - `TeamTask.Validate`, статусы, лимиты, DAG/циклы, writeScopes-нормализация
    и пересечения; `EventTeamTask.Valid`; JSON `omitempty` совместимость.
- Реализовать `domain/subagent.go`, `domain/team.go`, расширения
  `permission.go`/`event.go`.
- Готово, когда: `go test ./internal/domain` зелёный без I/O и новых
  зависимостей; старые JSON-фикстуры сессий/событий читаются.

### Этап 2. Вложенные Native-субагенты и `list_agents`

- Тесты `internal/adapters/native/tasks_test.go`, `factory_test.go`,
  `native/tasks` с fake repo:
  - root→child→grandchild успешен; глубина 2→3 отклоняется; `Parent==""`
    Depth>0 и Parent!="" Depth=0 отклоняются; fork снова root;
  - лимит 4 активных на дерево: два root-дерева независимы; слот
    освобождается после завершения/отмены; ошибка reserve откатывает запись;
  - наследование прав на каждом уровне (grandchild не шире child), preset
    (если PLAN1 готов) и запрет `spawn_agent` при исключённой группе;
  - `interruptChildren` рекурсивно отменяет подключённых, неподключённых и
    внуков; stop одного ребёнка не трогает sibling; `list_agents` показывает
    только своё поддерево с корректными handle/status/depth;
  - инструкции root/потомка/предела (обновить golden/характеризующие тесты).
- Реализовать изменения в `tasks.go`/`factory.go`/`native_child.go`
  (`NativeChildRequest` можно заранее расширить полем `Agent`, ветку внешних
  агентов включить на этапе 5).
- Готово, когда: unit/race-тесты `internal/adapters/native` и `app` зелёные;
  существующие `spawn/wait/send/stop`-сценарии для одного уровня сохранены
  (кроме осознанных изменений: depth1 теперь может spawn depth2).

### Этап 3. Доска задач: сервис, SQLite, инструменты, HTTP/UI-каркас

- Тесты `internal/app/team_test.go`, `apptest`-контракт `TeamRepo`,
  `internal/adapters/sqlite/team_test.go`, `migrations_test.go`,
  `internal/adapters/http/team_test.go`:
  - create/claim/complete/release/reopen/edit/delete/assign: права
    (владелец/root/чужой), CAS stale revision, unready/blocked зависимости,
    цикл/неизвестные зависимости, лимит 256, tombstone get/list;
  - root-резолв через ParentID-дерево, отказ внешним/архивным/чужим;
    владельцы-потомки любого уровня; удаление дочерней сессии не ломает
    доску, удаление root стирает таблицы (через `EraseSession`);
  - событие `team.task` публикуется после коммита и валидно; ошибки repo не
    публикуют событие; конкурентные claim/CAS под `-race`;
  - миграция `0057` на свежей БД и апгрейде с `0056`, откат при ошибке
    транзакции; HTTP auth/404/400/JSON.
- Реализовать `TeamRepo`/SQLite, `TeamBoards`, инструменты-провайдер `team`
  (через PLAN1 `ToolProvider` или временную обёртку до мержа PLAN1),
  `EventTeamTask`, HTTP `GET /api/sessions/{id}/team`, базовую панель
  `NativeTeamPanel` + API-клиент. Включить группу `team` в `default`/
  `orchestration` tool sets (согласовать изменение PLAN1 golden-набора).
- Готово, когда: unit/race/sqlite/http-тесты зелёные; в fake Native-рантайме
  инструменты доски вызываются и публикуют событие; существующие тесты
  наборов инструментов обновлены осознанно; UI-панель покрыта Vitest.

### Этап 4. Workflow/fan-out и tool-шаги (без произвольного кода)

- Тесты `internal/app/native_workflow_test.go`, `native_runtime_test.go`,
  `internal/adapters/native/workflow_test.go`:
  - парсер/валидация: поля, лимиты, неизвестные поля, дубли id, запрещённые
    tool-имена, размеры; шаблоны (строки/типы/отсутствующий путь);
  - sequential шаги; `foreach` с concurrency ≤ заявленной и ≤ активным слотам
    дерева; порядок результатов; `maxAgents` cap до старта лишнего;
    ошибки одного элемента не валят остальные;
  - `agent`-шаг создаёт Native-детей с ParentID/титулом/preset/prava,
    foreground без уведомлений; `model`/`permission_mode` валидируются;
  - `tool`-шаг идёт через permission/approval/read-only/hooks/timeout/
    repeat-guard; deny/ошибка инструмента — fatal и отмена оставшихся;
    вложенные tool-items не вызывают `workflow`/`spawn_agent`/`ask_user`;
  - timeout/ctx-cancel: прерывает активных и queued детей, возвращает
    ошибку, не оставляет горутин; `agentsStarted` корректен; результат
    усекается до 64 KiB; workflow отклоняется не-root/в auto-review;
  - race-тесты планировщика и `WaitWorkflowChild`.
- Реализовать `native_workflow.go`, порт `WorkflowAgents` и фабричную
  реализацию, интеграцию в `NativeRuntime.execute`/`ToolPolicy`/hooks,
  prompt-подсказку, тесты UI-рендера tool-item.
- Готово, когда: unit/race-тесты зелёные; существующие
  `native_runtime_test.go`/`factory_test.go` не деградировали; workflow с
  `read`/`grep` и `spawn`-моделями проходит интеграционный тест с fake
  provider; в auto-review/multi-run/fusion поведение не изменилось.

### Этап 5. Внешнее делегирование Native → Claude/Codex/OpenCode

- Тесты `internal/app/native_child_test.go`, `manager_test.go`,
  `internal/adapters/native/tasks_test.go`, `factory_test.go`,
  `internal/adapters/http/native_child_test.go`, fake CLI-интеграции:
  - `StartNativeChild` для Claude/Codex/OpenCode (с fake runtime/CLI):
    ParentID/title/model/mapped mode/CLI-проверка, worktree-откат, ошибка
    старта/отправки удаляет сессию; вложенный Native-родитель может
    породить внешнего ребёнка; UI `DelegateNative` с `Agent`;
  - маппинг прав/санкция Codex auto, сужение, запрет OpenCode в
    read-only/auto, `full-access` OpenCode; модель/effort/каталог
    `list_models({agent})`;
  - `spawn_agent` фон/форграунд для внешнего: доставка результата/ошибки в
    running и idle родителя (SteerWithNotice/новый ход), `Stopped` подавляет
    уведомление, `TrackBackgroundTask` ровно 1→0; `wait/send/stop_agent` по
    внешнему id с проверкой ParentID; `stop_agent`/interrupt родителя
    отменяет внешних детей; удаление/архивация/рестарт (сессия и история
    сохраняются, wait сообщает interrupted/detached);
  - race-тесты watcher/счётчиков/закрытия runtime; отсутствие утечек
    горутин после Close/Delete.
- Реализовать порт `ChildAgents` в Manager/Factory, ветку внешнего ребёнка в
  `StartNativeChild`, расширение `taskTools`/`reportToParent`/watcher,
  `list_agents`, UI-диалог.
- Готово, когда: Go unit/race + HTTP-тесты зелёные; fake CLI сценарии
  (Claude/Codex/OpenCode) детерминированно проходят; существующие
  `native_child_test.go`/`tasks_test.go` обновлены и не деградировали;
  Native-делегирование по умолчанию (`AgentNative`) ведёт себя как раньше.

### Этап 6. E2E, документация, финальная проверка

- Playwright: `native-orchestration.spec.ts` (nested spawn/grandchild,
  остановка каскада), `native-team.spec.ts` (доска: create/claim/complete
  через fake provider-цепочки + панель/событие/reload),
  `native-workflow.spec.ts` (fan-out + tool-шаг + отмена/таймаут),
  `native-external-delegate.spec.ts` (диалог/агент/CLI fake, ребёнок в
  дереве, permission request в ребёнке, фон-уведомление родителю); плюс
  прогон существующих `native.spec.ts`, `native-multi-run.spec.ts`,
  `native-review*`, `native-auto-review.spec.ts`.
- Vitest: `api.test.ts`, `events.test.ts`, `NativeTeamPanel.test.tsx`,
  `NativeDelegateDialog.test.tsx` (agent select/models/errors/OpenCode
  ограничение), `sessions.test` при необходимости; покрытие `src/lib`,
  `src/stores`, карточек запросов ≥80%.
- Документация: обновить `docs/native-runtime.md`; при необходимости
  короткие заметки о границах PTC/workflow в том же документе.
- Готово, когда: `make check` (линтеры, Go race, coverage gate, `tsc -b`,
  полный Playwright) зелёный; ручной smoke на fake CLI/`native-provider.mjs`
  без реальных подписок; документация соответствует поведению.

## TDD-план

- **Domain unit**: чистая валидация/лестницы прав/маппинг/графы/шаблоны
  (можно вынести шаблонизатор в domain/app без I/O); табличные тесты edge
  cases, никаких сетевых/файловых зависимостей.
- **App unit/race**: `TeamBoards` (CAS, права, гонки claim, ошибки repo),
  `NativeRuntime` workflow (запреты, hooks/таймауты через фейки PLAN1/PLAN3,
  отмена, утечки), `Manager` внешние дети/watcher/счётчики, вложенная
  валидация; `go test -race ./internal/app/... ./internal/adapters/native/...`.
- **Contract**:
  - `apptest`-контракт `TeamRepo` (sqlite + in-memory fake);
  - существующие `RuntimeContract` Claude/Codex/OpenCode/Native остаются
    барьером (протоколы не менялись);
  - характеризующий golden набора инструментов Native при пустом preset:
    добавились `list_agents`, `team_task_*`, `workflow` (root) — зафиксировать
    осознанно и отдельно проверить, что при исключённой группе/пресете
    поведение без изменений.
- **Adapters**: `native` tasks/factory с fake ConversationRepo/ChildAgents;
  `sqlite` миграции 0057 (fresh + upgrade с 0056, очистка при EraseSession,
  транзакции/CAS); `http` новый роут + delegate с `agent`; fake CLI
  интеграции Claude/Codex/OpenCode для внешних детей (существующие
  `testutil/fakeclaude`, `fakecodex`; для OpenCode использовать существующий
  fake server/тестовый рантайм).
- **Vitest**: API-клиент/типы, `events` reducer с `team.task`, панель доски
  (загрузка/пусто/ошибка/обновление/read-only), диалог делегирования
  (agent/model/permission/OpenCode/ошибки); порог покрытия ≥80% для
  `src/stores`, `src/lib`, карточек запросов; `npm run lint`/`tsc -b`.
- **Playwright** (детерминированно, фейковые CLI и `native-provider.mjs`, без
  сети/подписок):
  1. nested: fake provider scripted turns заставляют root → child →
     grandchild; проверка вложенных сессий в сайдбаре, `list_agents`,
     каскадного stop и лимита/ошибок; reload сохраняет дерево/результаты.
  2. team: root/child вызывают `team_task_*` (fake provider), панель
     показывает задачи/owner/deps/warnings, live-обновление по
     `team.task`, reload подгружает доску из SQLite; попытка чужой
     мутации — ошибка.
  3. workflow: root вызывает `workflow` с `foreach`→`agent` и `tool`
     (`read`/`bash` с approval/read-only), проверяются созданные сессии,
     финальный JSON, approval-запрос, таймаут/Stop → interrupt детей и
     ошибка в транскрипте.
  4. external: Native root через UI/вызов инструмента делегирует в fake
     Claude/Codex (и отказ OpenCode не-full-access); ребёнок появляется под
     root, открывается его чат, пользователь отвечает на permission request,
     результат приходит в родителя (foreground wait и background
     уведомление), stop/удаление/архивация работают.
- **Правило**: каждый этап добавляет тест до кода; для каждой
  пользовательской фичи — минимум один e2e; `make check` — перед мержем.

## Риски, edge cases, обратная совместимость

- **Рекурсия и циклы**: повреждённые `Parent`/`ParentID` (циклы, висячие
  ссылки) не должны вешать обход лимитов/board/delete; все обходы с
  visited/лимитом; глубина проверяется по `Depth` и цепочке.
- **Гонки**: `taskMu`/`Factory.mu`/`Manager.mu`/`saveMu` — не держать
  блокировки во время I/O/ожиданий; `reserveChild` под `taskMu` + слот
  освобождается на всех путях ошибок; workflow concurrency+spawn из разных
  агентов; watcher внешних детей и `TrackBackgroundTask` ровно один
  finish; закрытие runtime/Manager во время spawn/wait; целиком покрыть
  `-race` и тестами отмены.
- **Отмена/потеря результатов**:
  - Native fault: до выполнения tool call в историю пишется unknown outcome;
    workflow-дети/внешние дети при падении/рестарте могут остаться
    завершёнными/прерванными; повторный запуск не должен считаться
    автоматическим повтором побочных эффектов — модель видит unknown/error;
  - `stop_agent`/Stop: `result.Stopped` подавляет фоновое уведомление, но
    результат остаётся доступен `wait_agent`; родительский interrupt
    отменяет детей рекурсивно, но их сессии/транскрипты сохраняются для
    осмотра; workflow при отмене возвращает ошибку, не маскируя частичный
    успех;
  - внешний ребёнок после рестарта не получает фоновое уведомление (сессия
    остаётся); `wait_agent` сообщает interrupted/detached.
- **Потеря/дубли фоновых уведомлений**: watcher подписывается до старта
  задачи (нет гонки «быстрый ответ до подписки»), уведомление ровно один
  раз; при закрытом родителе счётчик освобождается без паники; Native
  `reportToParent` сохраняет retry при `ErrSessionBusy`; `DeletedSession`
  удаляет потомков первыми (существующее).
- **Права и безопасность**:
  - ребёнок не может превысить права родителя на любом уровне; маппинг
    Claude/Codex/OpenCode явный и покрыт тестами; OpenCode без full-access
    запрещён (нельзя проверить его ceiling); Codex auto при auto-родителе
    требует approval; worktree spawn требует approval;
  - hooks/PLAN1 `tool.before` не может ослабить permission/read-only;
    workflow `tool`-шаги не обходят approval/hooks/timeout/repeat-guard;
    `workflow` не может вызывать оркестрационные инструменты и `ask_user`;
  - доска авторизует по SessionID-дереву, не принимает чужие owner/root;
    текст задач — untrusted данные (в UI экранируется, в prompt — как
    данные); `writeScopes` — только advisory, не локи;
  - внешние CLI-дети используют собственные права CLI; go-chamber лишь
    выбирает режим/CLI и показывает их запросы; их внутренние субагенты
    остаются под их управлением.
- **Лимиты/ресурсы**: дерево активных 4/root, глубина 2, workflow maxAgents
  16/шаги 32/foreach 64/result 64 KiB, доска 256 задач; вложенные деревья
  увеличивают расход токенов (совокупный бюджет не ограничен в v1); дочерние
  session-и и events растут в SQLite; `list_agents`/`workflow` результаты
  ограничены; не держать в памяти дочерние транскрипты.
- **Обратная совместимость**:
  - старые сессии/`Conversation` без новых полей читаются; `Parent/Depth`
    уже были; новые JSON-поля `omitempty`; новые события не меняют
    существующие; `EventTeamTask` неизвестен старым клиентам — они его
    игнорируют (events reducer default);
  - `spawn_agent` без `agent`/`permission_mode` ведёт себя как раньше для
    Native; `DelegateNative` без `agent` = native; `NativeChildRequest`
    дополняется обратно совместимо; внешние адаптеры не меняют протоколы;
  - осознанные изменения поведения: (a) depth1-субагент теперь может
    спавнить depth2 (старые тесты `TestOnlyRootCanSpawnAgents` и
    child-инструкции обновляются); (b) лимит 4 становится на дерево, а не на
    Factory; (c) в набор инструментов Native добавляются `list_agents`,
    `team_task_*`, `workflow` (root) — golden и пресеты обновляются;
    (d) авто-review дополнительно блокирует workflow/team-мутации;
  - миграция `0057` только добавляет таблицы; откат/ошибка не трогает
    существующие таблицы; `EraseSession` расширяется аккуратно;
  - auto-review/multi-run/fusion/уже реализованные scheduler/jobs не
    меняются, кроме явных точек (auto-review запрет, fusion `busyParents`
    уже учитывает `ParentID`-детей любого агента).

## Открытые вопросы

1. **Лимиты конфигурируемые?** Оставить `Depth=2`/`Active=4` константами или
   добавить поля в `NativeRuntimeSettings` (миграция/UI PLAN3) с валидацией
   `0..4` и `1..16`? В плане — константы v1; смена лимита на лету во время
   активного дерева требует решения (как dsh: снижение не убивает живых).
2. **Доска всегда включена?** Группа `team` в `default` увеличивает prompt
   Native на 4 схемы; нужен ли per-root режим `/team on|off`/тумблер в UI
   (как dsh `agentTeam.enabled`, по умолчанию off)? Нужны ли мутации доски из
   UI (claim/complete/assign) или read-only достаточно?
3. **Workflow-формат**: достаточен ли декларативный JSON (шаги/foreach/
   шаблоны) или владельцу нужен именно исполняемый `run_code` (тогда —
   отдельный этап с goja/внешним runtime и явным opt-in)? Нужны ли
   `outputSchema`/structured output для agent-шагов, фоновый workflow,
   journal/resume, `workflow` из субагентов, внешние агенты в `agent`-шагах,
   worktree в agent-шагах?
4. **Внешние агенты**: допустим ли OpenCode при `auto` с одноразовым
   approval (сейчас запрещён вне full-access); нужна ли отдельная санкция
   Codex `auto` при `auto`-родителе; можно ли `send_agent` продолжать
   внешнего ребёнка (мы разрешаем) или считать его one-shot (как dsh
   external); какая видимость usage/стоимости внешних детей у родителя;
   нужно ли наследование `ApprovalReviewer` (Codex) и sync модели/effort
   при создании?
5. **Власть в дереве**: достаточно ли «только прямой родитель» для
   wait/send/stop и «root/владелец» для доски, или нужны сообщения между
   любыми членами дерева и остановка предком (как dsh)? Нужны ли
   человекочитаемые имена агентов (`lead/agent-N`) для ownerName вместо
   заголовков сессий?
6. **Цели и бюджет**: списывать ли токены субагентов с `Goal.TokenBudget`
   root; должен ли активный goal ждать завершения фоновых детей перед
   аудитом? В v1 — нет (цели и бюджеты детей раздельны); решение может
   изменить PLAN3-интеграцию.
7. **Доска и удалённые владельцы**: оставлять ли задачи в `in_progress` при
   удалении/архивации дочерней сессии (как dsh) или авто-освобождать
   (`pending` без owner)? Нужно ли чистить `team_tasks` при удалении
   дочерней сессии (в плане — нет, только root удаляет доску)?
8. **Интеграция с PLAN1/PLAN3**: точная форма портов `ChildAgents`/
   `WorkflowAgents` и место `workflow` (core runtime tool vs `ToolProvider`)
   финализировать при мерже PLAN1; поведение repeat-guard/таймаутов для
   вложенных tool-шагов workflow — считать ли их отдельными вызовами
   (в плане — да, проходят общий конвейер).

## Зависимости и оценка сложности

- **Зависимости**: PLAN1 (реестр инструментов/провайдеры, tool sets, hooks,
  preset-наследование, `ToolPolicy`) и PLAN3 (core runtime tools, таймауты,
  repeat-guard, паттерны событий/проекций) — обязательны для полного
  объёма; этапы 1–2 можно начинать параллельно с PLAN1, но этапы 3–5
  интегрируются с его контрактами. PLAN2 расширяет набор tool-шагов
  workflow автоматически; PLAN4 добавляет инструменты, доступные в
  `tool`-шагах, без изменений PLAN5. Внешние адаптеры и их тесты уже есть;
  новых внешних зависимостей (Node/goja) нет. Миграция `0057` должна быть
  перенумерована при конфликте с PLAN1–PLAN4.
- **Оценка сложности**: высокая (L/XL). Ориентировочно 6 этапов:
  domain + вложенные Native-субагенты — средняя (M), доска задач с
  CAS/SQLite/UI — средняя-высокая (M/L), workflow-движок с tool-шагами и
  лимитами — высокая (L), внешнее делегирование с watcher/правами/UI —
  высокая (L), e2e/документация — средняя (M). Основная сложность — не
  объём кода, а корректность отмены/счётчиков/прав в конкурентной среде и
  интеграция с PLAN1/PLAN3 без дублирования существующих механизмов.

## Краткое резюме

PLAN5 добавляет оркестрацию поверх существующих Native-субагентов: вложенность
до глубины 2 с лимитом 4 активных на дерево и рекурсивной отменой; общую
durable-доску задач дерева (SQLite + CAS + инструменты + событие/панель);
декларативный workflow/fan-out с agent- и tool-шагами, лимитами и отменой
(без произвольного JS/PTC-кода в v1); делегирование Native в Claude/Codex/
OpenCode как полноценных дочерних сессий через существующие адаптеры с явным
маппингом прав (OpenCode только при full-access) и фоновой доставкой.
Изменения — domain/app/adapters/http/sqlite/web и одна миграция `0057`;
multi-run/fusion/auto-review не переделываются. План разбит на 6 TDD-этапов
с unit/race/contract/Vitest/Playwright и критериями готовности; главные риски
— гонки watcher'ов/слотов, каскадная отмена и границы прав внешних агентов.
