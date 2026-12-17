# PLAN3 — Исполнение и гигиена цикла Native

Связь с макропланом: пункт 3 [PLAN.md](PLAN.md) («Исполнение и гигиена цикла
Native», P0). План опирается на [PLAN1.md](PLAN1.md) (реестр инструментов и
провайдеры, tool sets, hooks, `ToolPolicy`, command registry) и
[PLAN2.md](PLAN2.md) (новые инструменты Native, их таймауты и группы
инструментов). Сохраняются слои `domain → app → adapters`, один Go-бинарник,
встроенный frontend, TDD и обязательные e2e-сценарии для пользовательских
возможностей.

## Цель и границы

Цель — довести цикл исполнения Native до полноценного харнесса и защитить его
от типичных сбоев длинных автономных запусков:

- фоновые jobs для `bash` (`background: true`) с реестром, owner-scoping,
  выводом, `job_output`/`job_list`/`job_kill`, доставкой завершения и
  ограниченным переживанием сбоев;
- persistent shell: один shell на агента (runtime), сохраняющий `cd`,
  переменные окружения и функции между вызовами `bash`, с безопасным
  reset/таймаутом/отменой;
- общий механизм кооперативных таймаутов инструментов поверх контракта PLAN1;
- встроенная защита от точных повторов вызова инструмента
  (`repeat-tool-reminder`) — advisory-напоминание модели, а не блокировка;
- `todo_write` — сессионный список задач с событием/проекцией, UI и
  напоминаниями;
- модельные инструменты для целей (`get_goal`, `create_goal`, `update_goal`) и
  расписаний (`schedule_list`, `schedule_view`, `schedule_create`,
  `schedule_edit`), работающие через существующие доменные/прикладные сервисы
  и проверки прав.

### Что явно не входит

- Sandbox (workspace-write/Seatbelt для новых инструментов), browser-use,
  computer use, SSH, удалённые exec-hosts.
- Новые LLM-провайдеры Native, provider-расширения, desktop, i18n, TTS/voice,
  IM-коннекторы, LiveShare, marketplace.
- Переписывание цикла субагентов или объединение background subagents и jobs в
  один реестр (см. открытые вопросы).
- Внешние зависимости: persistent shell и jobs реализуются на stdlib
  (`os/exec`, pipes, `syscall`), без PTY и без новых модулей.
- Долгое хранение живых jobs после перезапуска процесса (см. дизайн и
  открытый вопрос).

## Текущее состояние по коду

Факты по прочитанному коду (без предположений):

### Цикл Native

- `internal/app/native_runtime.go`:
  - `NativeTools` = `Definitions()`, `NeedsApproval(call)`, `Execute(ctx, call)`.
  - `NativeRuntimeConfig` содержит `Tools`, `PrepareTools`, `ReadOnlyShell`,
    `PermissionRule`, `StopTask`, `GoalAuditor`, `OnTurnEnd` и др.; нет понятия
    фоновых jobs, персистентного shell, таймаутов инструментов, todo-списка,
    модельных goal/schedule-инструментов.
  - `runTurn` (строки 331–527) — цикл «модель → пакет tool calls → persist»;
    до выполнения каждого вызова пишется unknown outcome; tool-результаты
    коммитятся в `Conversation.Messages[start+i]` и сразу `persist`.
  - `definitions()` (строка 750) всегда добавляет `update_plan` и `ask_user` к
    `Tools.Definitions()`.
  - `execute` (строки 611–695): `update_plan` обрабатывается до создания item и
    до проверок прав; `ask_user` — после проверки known, но до
    `checkPermissionRule`; для остальных Tools идут `PermissionRule`,
    read-only/approval/grants и `Tools.Execute`.
  - `send`/`send`-опции (`nativeTurnOptions`) различают обычный ход,
    auto-review и review-handoff, но не хранят явно, был ли ход инициирован
    прямым вводом владельца (нужно для authority модельных инструментов).
  - `Steer`/`SteerWithNotice` кладут ввод в `r.steering`, который
    разбирается на границах шагов (`absorb`); ожидание инструмента не
    прерывается при появлении steering.
- `internal/app/native_plan.go`: `planTool` (`update_plan`) и `formatPlan`;
  один item `plan-<turn>` на ход, Markdown-чеклист. План участвует в
  compaction (`native_compaction_state.go`: `carryForward`, `summaryText`,
  `updatesPlan`) и handoff (`native_handoff.go`).
- `internal/app/native_tool_clearing.go`: старые выводы инструментов
  заменяются пометкой; `keptToolOutputs = {"ask_user", "update_plan"}`.
- `internal/app/native_runtime.go` `TrackBackgroundTask()` /
  `changeBackgroundCount()` / `EventBackgroundWork` уже умеют учитывать
  фоновую работу рантайма; `Manager.consume` делает `EventBackgroundWork`
  авторитетным счётчиком `BackgroundTasks` и будит очередь/идл-таймеры.

### Фоновые субагенты

- `internal/adapters/native/tasks.go`:
  - `taskTools` добавляет `spawn_agent`, `list_models`, `wait_agent`,
    `stop_agent`, `send_agent`; `spawn_agent` с `background:true` возвращает id
    сразу и шлёт `taskResult` с `status: "running"`.
  - `Factory.reportToParent` доставляет результат фонового ребёнка: в идущий
    ход через `SteerWithNotice`, простаивающему родителю — новым ходом
    `SendBackgroundResult` с `onStart`-освобождением счётчика; подавляет
    уведомление для `result.Stopped`.
  - `Factory.reserveChild` — лимит 4 активных дочерних агента, `interruptChildren`
    отменяет детей при interrupt родителя.
- `internal/app/native_runtime.go` `SendBackgroundResult` и `TrackBackgroundTask`;
  `internal/domain/item.go` содержит `Item.OutlivesTurn` — признак работы,
  переживающей ход (используется Claude/адаптерами и менеджером).
- Фоновых shell-jobs, реестра jobs и инструментов управления ими нет.

### Shell и вывод

- `internal/adapters/nativetools/tools.go`:
  - `Definitions()` отдаёт `read`, `write`, `edit`, `bash` + `ls`/`find`/`grep`;
    `bash` принимает `command` (string) и `timeout` (1..600, по умолчанию 120).
  - `NeedsApproval` — хардкод: без одобрения только `read`/`ls`/`find`/`grep`.
  - `shell` запускает `/bin/bash -c` на каждый вызов, `Setpgid: true`, timeout
    через `context.WithTimeout`, отмена/таймаут убивают группу процессов
    (`SIGKILL`), `WaitDelay: 1s`; env наследуется, для standalone-чата
    добавляется `GIT_CEILING_DIRECTORIES`; нет state между вызовами.
  - `ExecuteReadOnlyShell` для read-only запускает `sandbox-exec` (macOS
    Seatbelt) отдельным процессом; env минимальный.
  - `shellOutput` (`shell_output.go`): 32 KB голова/хвост, полный вывод до
    4 MiB сохраняется в `OutputDir` (`outputs/<session>`), сессия хранит 20
    файлов, `read` может открыть сохранённый файл.
- `internal/adapters/nativetools/read_only_shell.go`: Seatbelt-профиль и
  `readOnlyCommand`; на не-darwin отказ.
- Persistent shell отсутствует; каждая команда начинает с `Cwd` и чистым
  окружением.

### Таймауты инструментов

- Таймаут есть только у `bash` (`timeout` в аргументах, 1..600 с, по
  умолчанию 120 с). Остальные инструменты полагаются на `ctx` хода; общего
  per-tool timeout-контракта нет.
- `internal/adapters/mcpclient/client.go` уже ограничивает вызовы MCP
  (`context.WithTimeout(..., 2*time.Minute)`), старт — 20 с.
- `web_search`/`web_fetch` по PLAN2 получают собственные таймауты из настроек;
  `wait_agent` — окно 30 с; `job_output` (новый) — своё окно ожидания.
- Цикл `NativeRuntime.execute` не различает таймаут инструмента и отмену хода.

### Цели

- `internal/domain/goal.go`: `Goal` (`Objective`, `Status`, `TokenBudget`,
  `TokensUsed`, `TurnsUsed`, `BlockedStreak`, `AuditFailures`, `Note`,
  `Evaluating`), статусы `active/paused/blocked/budgetLimited/complete/
  usageLimited`, лимиты `GoalObjectiveLimit = 5000`,
  `GoalMaxAutoTurns = 20`, `GoalBlockedStreakLimit = 3`,
  `GoalAuditFailLimit = 2`; методы `Spend`, `SetBudget`, `Judge`,
  `AuditFailed`, `Continue`, `Pause`, `Resume`, `Progress`, `Summary`,
  `WithObjective`. Хранится в `Conversation.Goal` (JSON-тело
  `native_conversations`).
- `internal/app/native_goal.go`: разбор `/goal` (`ParseGoalCommand`:
  show/set/pause/resume/clear/budget), `goalPrompt`, `applyGoalCommand`,
  `goalCommand` (субагентам недоступно), `pursueGoal` (независимый аудитор
  возвращает `continue/complete/blocked`), `auditGoal`, `reportGoal` →
  `EventGoal`; `absorb` применяет `/goal` из steering.
- `internal/app/native_goal_actions.go`: `Manager.ChangeNativeGoal` —
  UI/API-путь с проверками (set только без цели; edit/resume/clear только для
  неактивной и не complete; запрет edit/clear во время активности); при
  перезапуске `restoreNativeGoal` ставит цель на паузу.
- `internal/app/manager.go`: `EventGoal` → `s.SetGoal` + `session.state`;
  `internal/adapters/http/native_goal.go`: `POST /api/sessions/{id}/goal`;
  UI `web/src/components/chat/NativeGoal.tsx` (`GoalStrip`, `GoalSettings`).
- Модельных инструментов целей нет.

### Расписание, очередь, задачи

- `internal/domain/task_schedule.go`: `TaskSchedule` (`once`, `daily`,
  `weekly`, `cron`, `At`, `Timezone`, `Times`, `Days`, `Cron`) и `Next`/
  `NextSeeded`; валидация в `Next`, включая DST.
- `internal/app/scheduled_tasks.go`: `ScheduledTaskInput` (`Name`, `Prompt`,
  `Cwd`, `Agent`, `Model`, `Effort`, `Enabled`, `Goal`, `TokenBudget`,
  `TargetSessionID`, `RunInWorktree`, `BaseBranch`, `CleanupWorktree`,
  `Schedule`), `ScheduledTask` (`ID`, `Revision`, `NextAt`, `PermissionMode`,
  `Loop`), `ScheduledRun`; `ScheduledTasks` — `List`, `Save`, `Delete`,
  `RunNow`, `Watch/Tick`, `Runs`; `Save` валидирует вход, цель через
  `domain.NewGoal`, target-сессию через `MessageQueue.scheduledTarget`,
  пересчитывает `NextAt`, запрещает менять loop-задачи. `ScheduledTasks` не
  имеет экспортируемого `Get` (только через `repo.GetScheduledTask`).
- `internal/app/scheduled_loops.go`: Markdown-циклы `.agents/loops/*.md`
  (sync, документ, enable/delete); задачи с `Loop != nil` — read-only через
  обычный `Save`/`Delete` (`errLoopSource`).
- `internal/app/scheduled_launch.go`: `LaunchScheduledTask` создаёт сессию/чат/
  worktree, ставит `OriginScheduled`, применяет goal или отправляет prompt.
- `internal/app/message_queue.go`: очередь пользовательских сообщений
  (`message_queue`), доставка планировщиком через `MessageQueue.send`
  (`OriginScheduled`, `GoalBudget` → `changeNativeGoal`), `readyForQueuedMessage`
  требует `BackgroundTasks == 0`.
- `internal/adapters/http/scheduled_tasks.go`: CRUD, preview cron, run now,
  runs, loop endpoints. UI: `web/src/components/sessions/ScheduledTasks.tsx`,
  `ScheduledTaskForm.tsx`, `ScheduledCronPreview.tsx`.
- Модельных инструментов расписаний нет.

### Todo/план и проекция сессии

- `internal/app/native_plan.go` — единственный «список задач» модели, но он
  привязан к ходу (`ItemPlan` id `plan-<turn>`) и не является сессионным todo.
- `internal/domain/session.go`: `SessionSnapshot` содержит live-поля `Goal`,
  `BackgroundTasks` (не сохраняются в SQLite, приходят из событий рантайма);
  колонки сессии — явный `sessionCols` в `internal/adapters/sqlite/store.go`.
- `internal/domain/event.go`: типы событий; `EventGoal`, `EventBackgroundWork`,
  `EventMessageQueueChanged` валидируются в `Event.Valid()`.
- `internal/app/manager.go`: `consume` перехватывает `EventGoal` и
  `EventBackgroundWork`, обновляет агрегат и публикует `session.state`
  (в лог как отдельные события не пишет); `stopLeftoverItems` при рестарте
  помечает незавершённые item'ы остановленными.
- `internal/adapters/sqlite/conversations.go`: `LoadConversation`/`SaveConversation`
  (JSON-body), `NativeGoals()` читает `json_extract(body, '$.Goal')` для
  восстановления цели до подключения рантайма.
- UI: `web/src/lib/events.ts` сворачивает `item.updated`/`text.delta`/
  `session.state`/`turn.*`; `Transcript.tsx` рисует `plan` как Markdown;
  `ChatHeader.tsx`/`NativeGoal.tsx` показывают цель; снимок сессии типизирован
  в `web/src/lib/api.ts`.

### Хранение, миграции, тесты

- SQLite-миграции `0001…0052`; PLAN1 добавляет `0053`/`0054`, PLAN2 — `0055`;
  следующая свободная для PLAN3 — `0056` (согласовать при мерже).
- `internal/adapters/http/native_runtime_settings.go` +
  `internal/app/native_runtime_settings.go`: singleton `NativeRuntimeSettings`
  (`TurnStepLimit`, 1..1000, default 100), `GET/PUT /api/settings/native`;
  репозиторий `nativeRuntimeSettingsRepo` читает/пишет `turn_step_limit`.
- Make/тесты: `make check` (race-Go, coverage gate, tsc, Playwright),
  `internal/app/*_test.go`, `internal/adapters/nativetools/*_test.go`,
  `e2e/tests/native*.spec.ts` с `e2e/fixtures/native-provider.mjs`.

Ключевые ограничения сейчас: нет фоновых shell-jobs и их контроля; `bash`
одноразовый и без persistent state; общих таймаутов инструментов нет;
повторяющиеся одинаковые вызовы никак не подсвечиваются; `update_plan`
не переживает ход как долговременный список и не имеет UI-проекции; модель не
может управлять целями и расписаниями, хотя сервисы для этого уже есть.

## Детальный дизайн

### 1. Фоновые jobs

#### Модель и реестр

- `internal/domain/job.go` (без I/O):
  ```go
  type JobStatus string // running, stopping, completed, killed, failed
  type Job struct {
      ID, Kind, Label string
      Status JobStatus
      Detail string
      ExitCode *int
      StartedAt, FinishedAt time.Time
      OutputBytes, DroppedBytes int
  }
  ```
  `Job.Valid()` проверяет непустые id/kind/label/статус; `SessionSnapshot`
  получает live-поле `Jobs []Job json:"jobs,omitempty"` (не сохраняется в
  SQLite, как `Goal`/`BackgroundTasks`).
- `internal/app/native_jobs.go`: процесс-локальный сервис `NativeJobs`
  (аналог `MessageQueue`/`ScheduledTasks`):
  - `Start(ctx, JobSpec) (Job, error)`: `JobSpec{Owner domain.SessionID, Kind,
    Label string, Run func(context.Context, *JobSink) JobOutcome}`. Проверяет
    наличие зарегистрированного владельца, лимит активных jobs на owner
    (константа 10 running+stopping; при превышении — ошибка до запуска работы с
    подсказкой kill/wait), присваивает id `<kind>-<16 hex>` (например,
    `bash-…`), регистрирует запись и запускает `Run` в горутине. Возврат до
    завершения работы.
  - Владелец — `SessionID` агента (корень или субагент); каждый рантайм при
    `Factory.Start` регистрирует `OwnerHooks` (`Publish(jobs)`,
    `TrackBackground() func()`, `Deliver(text, shown string, done func())`) и
    отменяет их при закрытии. Все операции (`Output`, `List`, `Kill`,
    `Remove`) проверяют owner: чужой/несуществующий id → понятная ошибка
    `job not found` (id не является секретом, граница — проверка owner).
  - `JobSink` в `app`: `Append(chunk string)` (кольцевой буфер), `Progress(line)`,
    `SetOutputPath(path)`; продюсер (`nativetools`) сам пишет полный вывод в
    `outputs/<session>/job-<id>.txt` через уже существующую механику
    `shellOutput` (до 4 MiB, 20 файлов на сессию), а кольцо в `NativeJobs`
    хранит 256 KiB последних байт для `job_output`/уведомлений. При переполнении
    кольца `DroppedBytes > 0`, модель видит пометку о потерянном префиксе и
    путь к spill-файлу, если он есть (UTF-8-границы не режутся).
  - `JobOutcome{Status completed|killed|failed, Detail string, ExitCode *int}`;
    settlement first-wins: `settle` идемпотентен, освобождает waiters,
    публикует свежий `Job` владельцу и запускает доставку уведомления (см.
    ниже). Терминальные записи хранятся до вытеснения (последние 20 на owner)
    или закрытия owner.
  - `Output(ctx, owner, id, wait bool, timeout time.Duration, yield <-chan
    struct{}) (string, bool, error)`: без `wait` — неблокирующе отдаёт
    непрочитанную дельту с курсора модели и строку статуса; при `wait` —
    ждёт settlement, timeout, отмену ctx или сигнал steering (см. ниже).
    Терминальное чтение один раз отдаёт остаток и фиксирует, что результат
    забран; повторное чтение — `(no new output)`. Пустой вывод — `(no new
    output)`. Ожидание с таймаутом возвращает `[status: running]`, не убивая
    job; если ожидание завершилось из-за steering — `[status: running, user
    steered]`.
  - `Kill(owner, id, reason)` посылает отмену продюсеру (для bash —
    `SIGKILL` всей группе процессов), переводит в `stopping`, возвращает
    текущий снапшот; потоки/процессы завершаются и settlement приходит
    штатно. `Kill` идемпотентен; для терминальной job возвращает её статус.
  - `List(owner)` — снапшоты всех живых/недавних job'ов owner'а.
  - `CloseOwner(owner)` и `Close()`: отменяют живые jobs (kill процесса),
    ждут завершения с ограниченным таймаутом (2–5 с), чтобы shutdown не
    зависал; отменяют pending-уведомления. Вызываются при закрытии runtime
    (удаление/архив сессии, `Factory.Close`, выход сервера).

#### Изменения `bash` и инструменты jobs

- Схема `bash` в `nativetools/tools.go` дополняется необязательным
  `"background": {"type":"boolean"}` (существующие вызовы не меняются).
  - `background:true` допустим только вне read-only/review (read-only
    запускает только Seatbelt-команду и фоновые задачи в песочнице не
    поддерживаются). Требует обычного approval для `bash` (как сейчас).
  - Запускает **отдельный** процесс `/bin/bash -c` в своей группе процессов
    (не persistent shell), с `Dir=Cwd`, env как у foreground `bash`.
    Возвращает JSON/текст `{"id":"bash-…","status":"running"}` и подсказку
    «You will be notified when it finishes; use job_output/job_kill».
  - Таймаут: для фоновой команды `timeout` по умолчанию 600 с, допустимо
    1..600 с; по истечении процесс убивается (`SIGKILL` группы), job
    завершается `failed` с detail `timeout after Ns` (частичный вывод
    сохраняется).
  - `nativetools.Tools` получает поля/интерфейсы `Jobs NativeJobStarter`
    (`Start(ctx, spec) (JobInfo, error)`), `SessionID domain.SessionID`,
    `PersistentShell bool/функцию`; в `main.go` они прокидываются в
    `Factory.Tools` (через `ToolBuild` PLAN1 или поля `nativetools.Tools`).
- Инструменты управления (в PLAN1-контракте — core-runtime tools в
  `internal/app`, группа `jobs`; см. раздел «Интеграция с PLAN1»):
  - `job_output({"id": string, "wait"?: boolean, "timeout_ms"?: integer})` —
    id обязателен, непустой; `timeout_ms` 1..600000, default 30000 (clamp к
    600000). Возвращает непрочитанный вывод + `[status: …]` + detail/exit
    code. `wait:true` блокирует до settlement/таймаута/steering. Успешное
    терминальное ожидание помечает job забранной и подавляет дублирующее
    уведомление.
  - `job_list({})` — по строке на job: `<id> [<kind>] <status> — <label>`,
    пусто → `(no background jobs)`; если у job есть unread output/result,
    достаточно id/статуса, детали читает `job_output`.
  - `job_kill({"id": string, "reason"?: string})` — запрашивает отмену;
    возвращает `cancellation requested` или текущий терминальный статус;
    kill, сделанный самой моделью, не вызывает completion-уведомление.
  - `NeedsApproval=false` для всех трёх (это управление уже одобренной
    фоновой работой; `bash` approval был при старте); permission rules
    применяются (Deny/Ask по имени/аргументам); `job_kill` в read-only/review
    разрешён (остановка работы не пишет файлы), `job_output`/`job_list`
    read-only.
- **Интеграция с циклом и очередью**: при старте job `OwnerHooks` вызывает
  `runtime.TrackBackgroundTask()` (увеличивает `background` рантайма,
  публикует `EventBackgroundWork`) и публикует `EventJobs` для `session.state`.
  Это не даёт `MessageQueue` доставлять сообщения и не переводит сессию в
  idle, пока job активен. На settlement счётчик уменьшается (через
  `Deliver`/`done`, как у `reportToParent`), публикуется обновлённый список
  jobs и `EventBackgroundWork`.
- **Доставка завершения**: при settlement, если job не убита самой моделью и
  не закрыта teardown'ом и результат ещё не забран ожиданием:
  - если ход владельца идёт и принимает steering — `SteerWithNotice(ctx,
    text, shown)` с текстом вида `Background job "…" completed [status:
    …]. This is an automatic notification, not a message from the user.\n\n
    <job id=… status=…>…</job>`; если непрочитанный вывод влезает в 2048
    байт — он в тексте, иначе `Read its output with job_output.`;
  - если владелец idle — `SendBackgroundResult(ctx, turn, text, done)` новым
    ходом (тем же механизмом, что фоновый субагент), помечая user-item как
    notice, а не как сообщение пользователя (не даёт direct-human authority
    для goal/schedule tools);
  - если ход идёт, но `acceptingSteer` уже false/окно закрылось — повтор
    через тот же цикл ожидания/`ErrSessionBusy`, что в `reportToParent`;
  - если владелец закрыт/остановлен — уведомление не шлётся, `done`
    вызывается для корректного счётчика.
- **Переживание restart**: в v1 живые jobs процесс-локальные и не
  восстанавливаются после перезапуска go-chamber (как `jobs-local` в dsh):
  дочерние процессы умирают вместе с процессом/`Close`; при штатном
  shutdown `CloseAll` убивает группы процессов. В UI после рестарта jobs
  пусты (live-поле снимка), а старые `session.state` события не воскрешают
  «running»; при желании позже можно переиспользовать tmux/терминалы или
  durable-store за новым интерфейсом, но в v1 это осознанный предел.
- **UI/HTTP**: снимок сессии получает `jobs`; новый `NativeJobsStrip` рядом с
  `GoalStrip`/`NativeMessageQueue` показывает активные/недавние jobs (метка,
  статус, длина вывода), кнопку Cancel. Для неё добавляется
  `POST /api/sessions/{id}/jobs/{job}/cancel` (auth как у сессий, owner =
  session id; ошибка 404 для чужого/неизвестного id) и `Manager`/`Config`
  доступ к `NativeJobs`. UI получает обновления через `session.state`
  (события `EventJobs`). В `Transcript` отдельные item'ы для job не нужны:
  вызов `bash` остаётся обычным tool item'ом с результатом «started job …».

#### Безопасность и границы

- Команда выполняется с теми же правами, что обычный `bash`; approval и
  permission rules действуют на старте. Owner fence не даёт субагенту/другой
  сессии читать или убивать чужие jobs.
- Вывод ограничен кольцом 256 KiB и spill-файлом 4 MiB; уведомление — 2 KiB;
  число активных jobs на owner — 10; число записей — 20. Ошибки валидации
  возвращаются до запуска процесса; лимит не ставит работу в очередь.
- `bash background` в `read-only`/review отклоняется; сам процесс запускается
  только после approval (или session grant/allow-rule/full-access).

### 2. Persistent shell

#### Модель и включение

- Глобальная настройка `NativeRuntimeSettings.PersistentShell` (bool, default
  **false** — сохраняет текущее одноразовое поведение и тесты). Хранится в
  singleton `native_runtime_settings` (миграция `0056`: `ALTER TABLE
  native_runtime_settings ADD COLUMN persistent_shell INTEGER NOT NULL
  DEFAULT 0 CHECK (persistent_shell IN (0,1))`); `NativeRuntimeSettingsRepo`
  получает `LoadPersistentShell`/`SavePersistentShell`,
  `GET/PUT /api/settings/native` — необязательное поле `persistentShell`
  (указатель в DTO, чтобы старый клиент без поля не сбрасывал значение);
  чекбокс в `NativeRuntimeSettings.tsx`.
- Shell живёт на **экземпляр `nativetools.Tools`** (то есть на один runtime
  агента: корень или субагент); субагенты не делят shell с родителем; при
  `Close`/закрытии runtime shell убивается. Owner-scoping получается
  естественно, глобального реестра не нужно.
- Настройка читается перед каждым foreground-вызовом `bash` через callback
  `UsePersistentShell(ctx) (bool, error)` (из `NativeRuntimeSettings`).
  Включение создаёт shell лениво при первом вызове; выключение/смена режима
  на `read-only`/review закрывает и сбрасывает существующий shell. В
  read-only всегда используется существующий одноразовый Seatbelt-путь
  (`readOnlyCommand`), persistent shell туда не допускается.

#### Процесс, протокол команд и вывод

- Запуск: `/bin/bash -s` (без профиля/rc, как сейчас без login), `Dir=Cwd`,
  `Env` как у foreground `bash` (включая `GIT_CEILING_DIRECTORIES` для
  standalone-чата), `Setpgid: true`, stdin/stdout/stderr — пайпы; `stderr`
  направляется в тот же pipe, что и `stdout` (единый порядок вывода, как в
  `shellOutput`), чтобы маркеры и вывод не перемешивались между разными
  дескрипторами.
- Каждая команда сериализуется мьютексом shell-сессии и оборачивается в одну
  строку с уникальным nonce-маркером:
  ```
  printf '\x1e<nonce>-start\x1e\n'; eval -- $'<escaped command>' </dev/null; __status=$?; printf '\x1e<nonce>-end:%d\x1e\n' "$__status"
  ```
  Экранирование `$'…'`: `\`, `'`, `\n`, `\r`, табы; NUL в команде
  отклоняется (argv всё равно не допускает NUL). `</dev/null` не даёт
  интерактивной команде (REPL/`cat`) прочитать поток следующих команд и
  маркеры. Одна физическая строка нужна, чтобы `eval` не зависел от чтения
  многострочного ввода.
- Читатель потока ищет start/end-маркеры с текущим nonce, пишет только байты
  между ними в `shellOutput{dir: OutputDir}` (та же bounded-механика: 32 KB
  голова/хвост, spill до 4 MiB, 20 файлов, UTF-8-границы) и разбирает код
  выхода. Промптов нет (не PTY), посторонние байты вне маркеров (например,
  от фонового `&` внутри shell) не попадают в результат команды и не ломают
  парсер; в документации рекомендуется для фоновой работы использовать
  `bash background`, а не `&` в persistent shell.
- Состояние между командами сохраняется естественно (`cd`, `export`,
  функции, активное окружение). Результат: вывод команды; при ненулевом коде
  — ошибка с `ExitCode() int` (как у текущего `bash`, чтобы runtime/item
  показывали exit code); при успехе — `err == nil`.
- Reset policy — «reset, never repair»:
  - явный `exit`/завершение shell до end-маркера: читаем частичный вывод,
    ждём exit code, закрываем процесс, помечаем shell отсутствующим,
    добавляем в результат/ошибку `[shell exited: code N; the next bash call
    starts fresh in <Cwd>]`;
  - timeout (аргумент `timeout`, default 120, 1..600) или отмена `ctx`:
    убиваем всю группу процессов (`SIGKILL -pgid`), ждём `WaitDelay`,
    закрываем shell, возвращаем частичный вывод + ошибку таймаута/`ctx.Err()`
    и пометку о сбросе; следующий вызов стартует новый shell;
  - ошибка запуска/инициализации/неожиданный EOF: закрываем, следующий вызов
    создаёт новый shell; в выводе — причина сброса.
- `Tools.Close()` (новый `io.Closer`, PLAN1-агрегат обязан его пробросить)
  закрывает shell и убивает его группу; вызывается при `Factory.OnClose`,
  удалении/архивации сессии, закрытии сервера. `Close` идемпотентен и не
  блокирует дольше ограниченного таймаута.

#### Безопасность и отмена

- Persistent shell — та же граница доверия, что и обычный `bash` в
  не-read-only режиме (произвольное исполнение кода от имени пользователя ОС,
  наследование env сервера). Новых прав он не даёт, но сохраняет состояние
  между вызовами: `cd`, экспортированные переменные/секреты остаются до
  сброса/закрытия; это документируется. Read-only/review никогда не используют
  persistent shell (для них — Seatbelt one-shot); при переключении в
  read-only shell закрывается.
- В субагенте свой `Tools`/shell; отмена хода (`ctx`) и interrupt убивают
  текущую команду и сбрасывают shell; `StopTask`/удаление сессии закрывают
  runtime → `Tools.Close` → shell убит. Никаких фоновых процессов за пределами
  управляемой группы.
- Вывод ограничен тем же `shellOutput`, что и раньше; spill-файлы удаляются
  существующим `SessionFiles` при удалении сессии (они в
  `outputs/<session>`).
- Отдельная команда `reset` не добавляется: сброс достигается `exit`,
  таймаутом, отменой или выключением настройки; это минимальный контракт.

### 3. Таймауты инструментов

- В контракт PLAN1 `Tool` добавляется поле `Timeout time.Duration` (0 = без
  общего лимита; динамический провайдер может задавать его в `ToolBinding`).
  Значение объявляет сам инструмент; глобального «все инструменты за N
  секунд» нет, потому что `ask_user`, `wait_agent`, `job_output(wait)` и
  `bash` имеют собственные осмысленные окна.
- В `NativeRuntime.execute` (после permission/approval/grants, только вокруг
  `Execute`) общий таймаут применяется так:
  - если `Timeout > 0`, производный `context.WithTimeoutCause(ctx, timeout,
    errToolTimeout)`; вызов инструмента получает этот ctx;
  - по завершении, если сработал именно наш cause (а не отмена/дедлайн
    внешнего `ctx` хода), возвращается типизированная ошибка
    `tool call timed out after <ms>ms` (структурный признак
    `nativeToolTimeoutError`); item помечается failed, как при любой ошибке
    инструмента, результат коммитится в историю, `tool.after`-хуки PLAN1
    всё равно выполняются (с исходным контекстом хода);
  - отмена хода (interrupt/остановка) по-прежнему даёт `ctx.Err()` и
    `Stopped`, не маскируется под таймаут инструмента;
  - ожидание approval/вопроса пользователя в таймаут **не входит**.
- Таймауты кооперативные: инструмент обязан уважать `ctx`; если он его
  игнорирует, рантайм ждёт завершения (как dsh timeout-policy). Для
  shell-инструментов жёсткое убийство обеспечивают сами инструменты
  (`bash`/persistent shell/фоновый job — kill process group).
- Конкретные бюджеты:
  - `bash` — собственный аргумент `timeout` (1..600, default 120; фоновый job
    — default 600), общий wrapper не дублирует и не меняет текст ошибок;
  - `ask_user`, `wait_agent` (30 с), `job_output(wait)` (свой `timeout_ms`),
    `web_search`/`web_fetch` (таймауты настроек PLAN2 + HTTP ctx), MCP-вызовы
    (уже 2 минуты в `mcpclient`) — без дополнительного wrapper'а, чтобы не
    менять существующие сообщения об ошибках и не резать легитимные
    ожидания;
  - локальные инструменты `read`, `write`, `edit`, `ls`, `find`, `grep`,
    `apply_patch`, `read_image`, `skill` — 60 с кооперативного предохранителя
    (IO уже ограничено размерами/количеством файлов); `update_plan`,
    `todo_write`, goal/schedule tools — 30 с (быстрые операции состояния);
  - будущие инструменты PLAN4/PLAN5 объявляют `Timeout` сами.
- PLAN2-инструменты (`web_*`) продолжают возвращать свои ошибки таймаута
  настроек; общий wrapper применяется к ним только если они явно не имеют
  собственного дедлайна — в плане фиксируем, что их `Timeout = 0`, а
  собственный HTTP-таймаут остаётся источником истины.

### 4. `repeat-tool-reminder`

- Встроенный в `NativeRuntime` (не внешний плагин) advisory-контролёр
  `repeatGuard` в `internal/app/native_repeat.go`; состояние — только в
  памяти рантайма (на агента; субагенты имеют свой рантайм и свой счётчик;
  после перезапуска/нового runtime цепочка начинается заново).
- Отслеживание ведётся на turn-горутине после каждого вызова инструмента
  (включая отказ permission/read-only, ошибку выполнения, unknown tool и
  таймаут): ключ — `(имя инструмента, канонизированные аргументы)`.
  Канонизация: JSON декодируется с `UseNumber` (числа сохраняют литерал),
  объекты рекурсивно сортируются по ключам, массив сохраняет порядок,
  сериализация без HTML-escape; невалидный JSON сравнивается как сырые
  байты. Точное совпадение с учётом порядка ключей; похожие, но разные
  аргументы не считаются повтором.
- Правила цепочки (по мотивам dsh `repeat-tool-reminder`):
  - пороги по умолчанию `[3, 5, 8]` последовательных повторов; на 3-м —
    короткое напоминание «You are repeating the exact same tool call … analyze
    the previous result … try a different approach or finish», на 5-м и 8-м —
    подробное с именем инструмента, числом повторов и превью аргументов
    (до 500 символов с `… (+N more chars)`); после 8-го цепочка молчит;
  - `exclude` (прозрачны: не увеличивают и не сбрасывают счётчик):
    `update_plan`, `todo_write`, `ask_user`, `get_goal`, `create_goal`,
    `update_goal`, `schedule_view`, `schedule_list` — служебные обновления
    между повторами не «отмывают» цикл; `job_list` намеренно не исключён,
    чтобы настойчивый поллинг jobs получал напоминание;
  - `restartAfter`: успешный вызов `wait_agent`, `job_output`, `ask_user`
    обнуляет цепочку без учёта как повтор (легитимное ожидание не должно
    давать напоминание); неудачный/отклонённый вызов считается как обычно;
  - любой новый пользовательский ввод (новый ход, steering без notice)
    сбрасывает цепочку; compaction цепочку не сбрасывает;
  - напоминание никогда не блокирует и не переписывает аргументы вызова.
- Доставка: reminder добавляется в `Conversation.Messages` как синтетическое
  user-сообщение (`<system-reminder>…</system-reminder>`) после записи
  результатов всего пакета tool calls (до следующего `infer`), как PLAN2
  добавляет user-сообщение с изображением; в transcript публикуется
  notice-item (`ItemAssistantMessage` с текстом напоминания, как
  `r.notice`), чтобы пользователь видел, почему модель сменила тактику.
  Содержимое не содержит секретов сверх уже переданных аргументов и
  ограничено по длине.
- Взаимодействие с PLAN1 hooks: guard наблюдает факт вызова/результат после
  `tool.after`; `Feedback` хуков не влияет на подсчёт; `tool.before` deny
  считается попыткой (важно для зацикленного запрещённого вызова). Пороговые
  константы — в `native_repeat.go`; вынесение в настройки/UI — открытый
  вопрос, в v1 без настройки.

### 5. `todo_write` (сессионный список задач)

- `internal/domain/todo.go`:
  ```go
  type TodoStatus string // pending, in_progress, completed
  type TodoItem struct { Content string; Status TodoStatus }
  ```
  `ValidateTodos(items) error`: ≤ 50 пунктов, content после trim непустой,
  ≤ 500 рун/2000 байт (UTF-8), уникальные content, статус из enum, не более
  одного `in_progress` (согласовано с `update_plan`), пустой список допустим
  и означает очистку. `Conversation` получает `Todos []TodoItem
  json:"Todos,omitempty"` (хранится в JSON `native_conversations`, отдельной
  таблицы не нужно); при fork (`Factory.Start` с `req.Fork`) `Todos`
  обнуляются вместе с `Goal`/`Usage` (новая ветка начинает список заново).
- Инструмент `todo_write` — core-runtime tool в `internal/app/native_todo.go`
  (аналог `update_plan`): схема
  `{"todos":[{"content":string,"status":"pending"|"in_progress"|"completed"}]}`
  (`required:["todos"]`, `additionalProperties:false` на обоих уровнях),
  `NeedsApproval=false`, группа `todo`, доступен корню и субагентам (у
  каждого свой `Conversation.Todos`), разрешён в read-only. Валидирует
  аргументы `DisallowUnknownField`, обновляет `Conversation.Todos` (копия),
  возвращает `Updated todo list: <pending> pending, <inProgress> in progress,
  <completed> completed.` (или `Todo list cleared.` для пустого).
- Событие и проекция:
  - `domain.EventTodo` (тип `"todo"`) с полем `Todos []domain.TodoItem` в
    `Event` (`Valid()` требует непустой sessionId; nil/пустой список
    нормализуется в пустой срез). Рантайм после изменения `Conversation.Todos`
    эмитит `EventTodo{SessionID, Todos}`.
  - `Manager.consume` перехватывает `EventTodo` (как `EventGoal`): вызывает
    `s.SetTodos(ev.Todos)`, публикует `session.state`; сам `EventTodo` в
    лог не пишется (живая проекция). `SessionSnapshot` получает
    `Todos []domain.TodoItem json:"todos,omitempty"`; `Session.SetTodos`/
    `Snapshot` копируют срез.
  - Восстановление до подключения рантайма: расширить `NativeGoalReader`
    методом `LoadTodos(ctx, id) ([]domain.TodoItem, error)` (`sqlite`
    читает `json_extract(body, '$.Todos')`), `Manager.Restore`/`restoreNativeGoal`
    поднимает todos в сессию; после `Factory.Start` рантайм вызывает
    `ReportTodos()` (аналог `ReportGoal()`), чтобы снимок совпал с
    `Conversation.Todos`. `internal/adapters/http` ничего нового не требует:
    список приходит в snapshot и `session.state`.
- UI: `web/src/lib/api.ts` — тип `TodoItem`/`todos?` в `Session`;
  `web/src/components/chat/NativeTodo.tsx` — компактная панель/чеклист
  (паттерн `GoalStrip` + `WorkflowDetails`: свёртываемая, счётчики
  `done/total`, статусы `[x]`/`in_progress`/`[ ]`, отметки read-only, т.к.
  список принадлежит агенту); подключается в `Chat.tsx` рядом с
  goal/message-queue; обновляется из snapshot без нового HTTP-запроса.
  Существующий `update_plan` остаётся отдельным (план хода в transcript,
  участвует в compaction/handoff и `Start from plan`); `todo_write` — durable
  сессионный список в UI-проекции. В системный prompt добавляется короткая
  строка про `todo_write` для многошаговой работы.
- Напоминания (advisory, как у dsh `tool-todo`):
  - константа `todoReminderSteps = 20` assistant-шагов; напоминание
    срабатывает перед `infer`, если последний `Conversation.Todos` содержит
    `pending`/`in_progress`, инструмент `todo_write` всё ещё доступен, и с
    момента последнего `todo_write` или последнего напоминания прошло ≥ 20
    assistant-сообщений; счётчик вычисляется по `Conversation.Messages`
    (ищем последний assistant tool call `todo_write` или маркер
    напоминания) — отдельного хранилища не нужно, переживает рестарт в
    пределах сохранённой истории, после compaction счётчик может сброситься
    (допустимо); пустой список или все `completed` отключают напоминания;
  - текст: `<system-reminder> An open task list has remained unchanged …
    Reconcile it with actual progress … invoke todo_write with the entire
    replacement array … If tracking adds no value, clear the list with
    todos: []. Current todo list: …` с выдержкой, центрированной на первом
    незавершённом пункте, лимит 8 KiB / 50 пунктов;
  - доставляется синтетическим user-сообщением (и notice-item в UI), не
    блокирует ход; напоминание сбрасывает интервал; после доставки модель
    может обновить список через `todo_write`; в `keptToolOutputs` добавлять
    `todo_write` не нужно (результат короткий), сам список живёт в
    `Conversation.Todos`.
- Права: permission rules применяются (Deny/Ask); `todo_write` не требует
  approval и разрешён в read-only; в `default`/`coding`/`read-only` tool sets
  группа `todo` включена.

### 6. Модельные инструменты целей

Реализуются как core-runtime tools в `internal/app/native_goal_tools.go`
(группа `goals`, только для root Native, т.е. `Conversation.Parent == "" &&
Depth == 0`; субагентам не показываются и отклоняются). Используют
`domain.Goal` и `applyGoalCommand`-семантику, но с проверкой authority и
прав; состояние по-прежнему хранится в `Conversation.Goal` и публикуется
`EventGoal`.

| Инструмент | Аргументы | Действие | NeedsApproval |
|---|---|---|---|
| `get_goal` | `{}` | JSON `{goal: null}` или `{goal: {objective, status, tokenBudget, tokensUsed, turnsUsed, note}}` | `false` |
| `create_goal` | `{objective: string, tokenBudget?: integer >= 0}` | создаёт активную цель, если цели нет; валидация `domain.NewGoal`; `SetBudget`; `ReportGoal` | `true` |
| `update_goal` | `{action: "edit"\|"pause"\|"resume"\|"clear", objective?: string, tokenBudget?: integer >= 0, reason?: string}` | изменяет существующую цель; возвращает JSON-снимок | `true` |

Правила:

- `get_goal` доступен всегда (root, не read-only-ограничение); для субагента
  инструмент скрыт, прямой вызов → ошибка `goals are unavailable to
  subagents`.
- `create_goal`:
  - только при отсутствии текущей цели (иначе ошибка «clear or update the
    existing goal»); objective валидируется `domain.NewGoal` (≤ 5000 байт),
    tokenBudget ≥ 0 (0/опущен = без лимита), верхняя граница приводится к
    int64 без переполнения;
  - authority: ход должен содержать прямой ввод владельца (см. ниже);
    auto-review, review-handoff, scheduled-run (`OriginScheduled`), фоновое
    уведомление/steering-with-notice и субагент — отказ
    `this goal operation requires a direct human turn`;
  - ставит цель `active`, эмитит `EventGoal`; текущий ход после завершения
    шага сам начнёт преследование (`goal.Active()` в `runTurn`), либо модель
    продолжит работу.
- `update_goal`:
  - `edit`: пока цель не `complete`; `objective` (если задан) через
    `Goal.WithObjective`, `tokenBudget` через `SetBudget`; допускается и
    для активной цели (меняет бюджет/формулировку на лету; если цель
    `budgetLimited`, поднятие бюджета не переводит её в active — это делает
    `resume`; пустой `edit` без полей — ошибка);
  - `pause`: `Goal.Pause(reason или "paused by the model")`; для активной
    цели останавливает дальнейшие продолжения после текущего шага; не
    трогает уже идущий запрос;
  - `resume`: только из `paused`/`blocked`/`budgetLimited`; `Goal.Resume()`
    сам отклоняет исчерпанный бюджет (`token budget reached; raise it before
    resuming`); для `active`/`complete` — ошибка; запускает `goalPrompt`
    только со следующего цикла/хода (не внутри уже идущего шага);
  - `clear`: удаляет цель (`Conversation.Goal = nil`), в т.ч. завершённую;
    для активной цели — прекращает преследование; требует direct-human;
  - **`complete`/`blocked` моделью запрещены**: независимый аудитор
    (`pursueGoal`/`auditGoal`) остаётся единственным источником вердикта
    `complete`/`blocked`; в описании инструментов это явно сказано.
- Authority `directHuman`: в `NativeRuntime` заводится per-turn флаг (с
  мьютексом/атомиком, читается turn-горутиной): устанавливается в `send`
  по `OriginOf(ctx) == ""` и отсутствию `options.autoReview`,
  `options.reviewResult`, признака фонового уведомления
  (`SendBackgroundResult` помечает `backgroundNotice`), и обновляется в
  `Steer` при пользовательском вводе (`OriginOf(ctx) == ""`, без notice);
  synthetic-сообщения (goal prompt, todo reminder, background notice,
  auto-review) authority не дают. `SendGoal` из `/goal`/UI с пустым origin —
  human; из планировщика (`OriginScheduled`) — нет.
- Права: permission rules проверяются для всех goal tools (в `execute` до
  вызова handler'а; `Deny` → ошибка, `Ask` → approval-карточка); мутации
  имеют `NeedsApproval=true`, поэтому в read-only/review блокируются
  существующей логикой; `AllowForSession` работает по точным аргументам
  (новая правка с другими аргументами спросит снова). В read-only tool set
  остаётся только `get_goal`.
- События/результат: любая мутация вызывает `ReportGoal()` (`EventGoal`),
  Manager обновляет `Session.Goal`/UI; `runTurn` выставляет `TurnResult.Goal`
  при `goalCommand || pursued` (при необходимости расширить условие, если
  модель создала/изменила цель в ходе без преследования — достаточно
  `goalCommand || pursued || goalMutated`). Ошибки валидации/authority
  возвращаются как обычная ошибка инструмента (модель видит текст и
  исправляется).
- Форк/субагенты: в форке цель, как сейчас, обнуляется; в субагенте
  инструменты недоступны и `Conversation.Parent != ""` защищает даже прямой
  вызов.

### 7. Модельные инструменты расписаний

Реализуются как core-runtime tools `internal/app/native_schedule_tools.go`
поверх существующего `ScheduledTasks` (новый маленький интерфейс
`NativeScheduleService`: `List`, `Get`, `SaveExpected`/`Save`, `Delete`);
доступны только root Native-сессии (`Conversation.Parent == "" && Depth == 0`),
субагентам инструменты не показываются и отклоняются
`a delegated subagent cannot use scheduled tasks`.

| Инструмент | Аргументы | NeedsApproval |
|---|---|---|
| `schedule_list` | `{active?: boolean, limit?: integer, offset?: integer}` | `false` |
| `schedule_view` | `{id: string}` | `false` |
| `schedule_create` | `{name, prompt, schedule: TaskSchedule, target?: "this_session"\|"new_session", goal?: boolean, tokenBudget?: integer, model?, effort?, permissionMode?, enabled?: boolean}` | `true` |
| `schedule_edit` | `{id, action: "update"\|"pause"\|"resume"\|"delete", expectedRevision?: integer, name?, prompt?, schedule?, goal?, tokenBudget?, enabled?}` | `true` |

Детали:

- `schedule_list`: читает `ScheduledTasks.List` (скрытые shadowed
  loop-задачи уже отфильтрованы), сортирует/пагинирует (limit 1..100,
  default 50, offset ≥ 0), возвращает компактный JSON `{items, total,
  limit, offset}` с полями `id`, `name`, `enabled`, `nextAt`, `schedule`,
  `targetSessionId`, `goal`, `tokenBudget`, `revision`, `loop` (bool/path) —
  без секретов. Ошибки репозитория — обычная ошибка инструмента.
- `schedule_view`: `Get(ctx, id)` (новый метод `ScheduledTasks.Get` поверх
  `repo.GetScheduledTask`); неизвестный id → `{id, code:
  "schedule_not_found"}`/ошибка; возвращает полный `ScheduledTask`
  (включая `Revision`, `NextAt`, `PermissionMode`, `Loop`).
- `schedule_create`:
  - вызывает `ScheduledTasks.Save(ctx, "", input)` с валидацией сервиса
    (`Name` 1..80, непустой `Prompt`, `schedule` через `domain.TaskSchedule`,
    `Goal` требует Native и применяет `domain.NewGoal`, `TokenBudget` ≥ 0,
    `RunInWorktree` и т.п. не доступны через схему v1);
  - `target` по умолчанию `this_session`: `TargetSessionID = текущая сессия`,
    `Agent = native`, `Cwd` заполнит `Save` из target-сессии; для
    субагента/недоступной/архивной target-сессии сервис вернёт ошибку;
    `goal:true` для target-сессии проверяется существующим `Save`
    (`target.ParentID == ""`); при доставке в ту же сессию, если она занята,
    сообщение встанет в `MessageQueue` (существующая механика);
  - `new_session`: `Cwd = текущий Cwd сессии`, `Agent = native`, без
    `TargetSessionID`; для чат-сессии без проектного каталога
    (`ChatWorkspace != ""`) v1 возвращает ошибку «new scheduled sessions
    from a chat are not supported; use this_session» (чтобы не создавать
    проектную сессию внутри служебной папки чата); `RunInWorktree` в v1 не
    выставляется через модель (UI/API по-прежнему умеет);
  - `enabled` default true; `model`/`effort`/`permissionMode` опциональны и
    валидируются существующими `ValidateModelChoice`/`resolveNativeTurnModel`
    (пустой effort при заданной модели допустим, как в `Save`); `goal:true`
    с `tokenBudget` использует `Run as goal`-путь планировщика; ответ —
    созданный `ScheduledTask` JSON.
- `schedule_edit`:
  - `Get` → если `task.Loop != nil` → ошибка `use the loop's Markdown file`
    (loop-задачи модель не редактирует/не удаляет; их меняет только UI/файл);
  - если задан `expectedRevision` и он не совпадает с `task.Revision` →
    `schedule_conflict`, ничего не меняется; для `update`/`delete` сервис
    дополнительно проверяет ревизию атомарно (новый `SaveExpected`/`Delete`
    с expected revision через `WHERE id=? AND revision=?`, чтобы гонка с
    UI не перезаписала чужую правку);
  - `update`: мёржит переданные `name`/`prompt`/`schedule`/`goal`/
    `tokenBudget`/`enabled` в текущий `ScheduledTaskInput` (непереданные
    поля сохраняются; `target` не меняется в v1), вызывает валидацию и
    пересчёт `NextAt` через `ScheduledTasks.Save`; смена prompt/расписания
    проверяет future-дату для `once`; ответ — обновлённая задача;
  - `pause`/`resume`: меняют `Enabled=false/true` через тот же путь; `resume`
    исчерпанного `once` в прошлом → ошибка валидации;
  - `delete`: вызывает `Delete` (только не-loop; удаляет задачу и связанные
    queued scheduled-сообщения существующим SQL-кодом); ответ
    `{id, deleted: true}`;
  - `goal`/`tokenBudget` позволяют модели включить/выключить Run as goal и
    поправить бюджет цели расписания — это и есть «пауза/бюджет» в контексте
    расписаний.
- Authority и права:
  - мутации (`schedule_create`, `schedule_edit`) требуют direct-human ввода
    в текущем ходе (та же проверка, что для целей); автономный запуск
    расписания (`OriginScheduled`), фоновое уведомление, auto-review,
    review-handoff и субагент не могут создавать/менять/удалять расписания.
    Осознанное упрощение относительно dsh (где running scheduled task может
    править себя при прежней авторизации): в v1 такого исключения нет,
    правка идёт только из прямого диалога владельца;
  - `NeedsApproval=true` для мутаций (карточка approval показывает аргументы
    и валидацию; `AllowForSession` по точным аргументам); read-only/review
    блокируют мутации; `schedule_list`/`schedule_view` read-only без
    approval; permission rules применяются ко всем (ресурс — компактный JSON
    аргументов, как у прочих инструментов);
  - системный prompt root-агента получает короткую политику: создавать/менять
    расписания только по явной просьбе пользователя, сначала
    `schedule_view`/список, использовать `expectedRevision`, не трогать
    loop-задачи, помнить, что задача в текущей сессии доставляется в
    очередь/ход.
- Ответы — канонический JSON (как dsh): модель видит id/revision/nextAt и
  может ссылаться на них; ошибки валидации/конфликта — короткие коды/тексты
  без деталей SQLite.

### Интеграция с PLAN1: runtime-инструменты, tool sets, hooks

- PLAN3 добавляет core-runtime tools: `todo_write`, `get_goal`,
  `create_goal`, `update_goal`, `schedule_list`, `schedule_view`,
  `schedule_create`, `schedule_edit`, `job_output`, `job_list`, `job_kill`.
  Они объявляются в `internal/app` (дескриптор `Spec` + `Group` +
  `NeedsApproval` + `Handler`), а не в адаптере, потому что нужны
  `Conversation`, owner `SessionID`, direct-human authority и сервисы app.
  Это расширение механизма PLAN1 `ToolPolicy`/core tools (сейчас там
  `update_plan`/`ask_user`): `NativeRuntime.definitions()` собирает
  выбранные core-tools и `Tools.Definitions()`; `execute` для новых
  core-tools проходит полный путь known → `checkPermissionRule` →
  read-only/approval/grants → handler (для legacy `update_plan`/`ask_user`
  сохраняем текущие быстрые пути, пока PLAN1 не переведёт их на общий
  lifecycle; hooks PLAN1 применяются к ним и к новым tools). Агрегаты
  `taskTools`/`knowledgeTools`/`mcpclient.Dynamic`/PLAN1-реестра новых
  инструментов не требуют, кроме проброса `io.Closer` (`Tools.Close` для
  persistent shell/jobs).
- Группы инструментов и обновление встроенных наборов PLAN1:
  - `todo` — `todo_write`;
  - `goals` — `get_goal`, `create_goal`, `update_goal`;
  - `schedule` — `schedule_list`, `schedule_view`, `schedule_create`,
    `schedule_edit`;
  - `jobs` — `job_output`, `job_list`, `job_kill` (+ `bash` с `background`
    остаётся в группе `shell`);
  - `default` — все группы (включая новые); `coding` — `files` + `shell` +
    `plan` + `interaction` + `todo` + `jobs`; `read-only` — только
    read-only-совместимые имена (`todo_write`, `get_goal`, `schedule_list`,
    `schedule_view`, `job_list`, `job_output`; мутации не входят и всё равно
    блокируются `NeedsApproval`); `orchestration` — `agents` + `jobs` +
    `todo`; `knowledge`/`mcp` без изменений.
- Timeout PLAN1 `Tool.Timeout` (см. раздел 3) применяется и к provider-tools
  PLAN2, и к core-tools (кроме self-managed).

## Изменения по слоям и хранение

| Слой / файл | Изменения |
|---|---|
| `internal/domain/todo.go` (новый) | `TodoStatus`, `TodoItem`, `ValidateTodos` (без I/O) |
| `internal/domain/job.go` (новый) | `JobStatus`, `Job`, `Valid()`; live-тип для snapshot/event |
| `internal/domain/model.go` | `Conversation.Todos []TodoItem`; fork очищает todos |
| `internal/domain/event.go` | `EventTodo`, `EventJobs` (тип, поля `Todos []TodoItem`, `Jobs []Job`), валидация |
| `internal/domain/session.go` | `SessionSnapshot.Todos`, `SessionSnapshot.Jobs` (live, `omitempty`); `Session.SetTodos/SetJobs`, копирование в `Snapshot` |
| `internal/app/native_jobs.go` (новый) | `NativeJobs` (реестр, owner hooks, лимиты, кольцо/spill-метаданные, wait/yield, notification, CloseOwner/CloseAll), `JobSpec/JobSink/JobOutcome` |
| `internal/app/native_todo.go` (новый) | `todo_write` handler, `ReportTodos`, напоминания/рендер выдержки |
| `internal/app/native_goal_tools.go` (новый) | `get_goal/create_goal/update_goal`, authority, JSON-ответы |
| `internal/app/native_schedule_tools.go` (новый) | `schedule_list/view/create/edit`, authority, маппинг на `ScheduledTasks` |
| `internal/app/native_job_tools.go` (новый/или в `native_jobs.go`) | `job_output/job_list/job_kill`, формат статусов/ошибок |
| `internal/app/native_repeat.go` (новый) | `repeatGuard`, канонизация аргументов, пороги/исключения/restartAfter, reminder |
| `internal/app/native_runtime.go` | поля конфига (`Jobs`, `Schedules`, `Cwd`, `ChatWorkspace`, timeouts), direct-human tracking, вызов guard/timeout, core-tools definitions/execute, `EventTodo`/`EventJobs` emission, reminder injection |
| `internal/app/native_goal.go` / `native_goal_actions.go` | общие helper'ы для валидации/применения goal-команд из tools (без дублирования логики); события/ReportGoal |
| `internal/app/scheduled_tasks.go` | `Get(ctx,id)`, `SaveExpected`/`DeleteExpected` (атомарная проверка revision) для модельных tools; существующие методы/HTTP не ломаются |
| `internal/app/native_runtime_settings.go` | `PersistentShell` (+ repo-методы/валидация), default false |
| `internal/app/manager.go` | `consume` обрабатывает `EventTodo`/`EventJobs` → `s.SetTodos/SetJobs` + `session.state`; `Restore` поднимает todos из `NativeGoalReader.LoadTodos`; при необходимости `DirectHuman`/origin не меняются; доступ к `NativeJobs` для cancel/cleanup |
| `internal/app/ports.go`/`native_goal_actions.go` | `NativeGoalReader.LoadTodos` (или отдельный порт); `NativeScheduleService`; `JobsOwnerHooks` |
| `internal/adapters/nativetools/tools.go` | `bash` schema `background`; `Tools` поля `Jobs`, `SessionID`, `UsePersistentShell`; ветка background-job; `Tools.Close`; persistent shell selection |
| `internal/adapters/nativetools/persistent_shell.go` (новый) | долгоживущий bash, маркеры, чтение/парсинг, timeout/cancel/exit/reset, bounded output |
| `internal/adapters/nativetools/shell_output.go` | при необходимости выделить общий writer/спилл для jobs или переиспользовать `shellOutput` |
| `internal/adapters/native/factory.go` | поля `Jobs`, `Schedules`, `LoadPersistentShell`; регистрация owner hooks в `NativeJobs` при `Start`, `CloseOwner` при `OnClose`; новые инструкции; проброс `Tools.Close`; fork очищает todos; `ReportTodos` |
| `internal/adapters/sqlite/conversations.go` | `LoadTodos` (`json_extract(body,'$.Todos')`) |
| `internal/adapters/sqlite/native_runtime_settings.go` + `migrations/0056_*.sql` | колонка `persistent_shell` (ALTER TABLE, default 0), загрузка/сохранение |
| `internal/adapters/http/native_runtime_settings.go` | необязательное `persistentShell` в GET/PUT (указатель при записи) |
| `internal/adapters/http/sessions.go`/`native_jobs.go` (новый) | `POST /api/sessions/{id}/jobs/{jobId}/cancel` (auth, owner fence, 404/400) |
| `cmd/go-chamber/main.go` | создание `nativeJobs`, передача в factory/manager/HTTP; `nativeFactory.Schedules = scheduledTasks` после создания; `LoadPersistentShell`; cleanup (`CloseAll`) на shutdown |
| `web/src/lib/api.ts` | `Session.todo`/`Session.jobs`, `TodoItem`, `Job`; `cancelNativeJob`; типы настроек `persistentShell` |
| `web/src/components/chat/NativeTodo.tsx` (новый) | панель/чеклист сессионного todo (свёртываемая, счётчики, read-only статусы) |
| `web/src/components/chat/NativeJobsStrip.tsx` (новый) | статус jobs, метка, вывод-подсказка, Cancel |
| `web/src/components/chat/Chat.tsx` / `NativeGoal.tsx`/`ChatHeader` | вставка Todo/Jobs strip рядом с goal/queue; без изменения существующих контрактов |
| `web/src/components/shell/NativeRuntimeSettings.tsx` | чекбокс Persistent shell с подсказкой о сбросе/read-only/секретах |
| `docs/native-runtime.md` | разделы про jobs, persistent shell, таймауты, repeat-reminder, todo_write, goal/schedule tools, права и лимиты |
| тесты | новые unit/race/contract/HTTP/SQLite/Vitest/Playwright, обновление golden-набора инструментов |

### События и порты (сводно)

- Новые доменные события: `EventTodo` (`todo`) с `Todos []TodoItem`;
  `EventJobs` (`job`/`jobs`) с `Jobs []domain.Job` — оба живые проекции,
  перехватываются `Manager.consume` в `session.state` (как `EventGoal`), в
  `Event.Valid()` валидируются. Новые item-kind'ы не вводятся.
- Новые порты/интерфейсы прикладного слоя: `NativeJobStarter` (для
  `nativetools` — старт background bash), `NativeScheduleService` (для
  schedule tools), `NativeJobs` owner hooks (регистрация рантайма,
  публикация списка, delivery и background count), расширение
  `NativeGoalReader` (`LoadTodos`), `NativeRuntimeSettingsRepo`
  (`Load/SavePersistentShell`).
- Никаких новых HTTP-полей в существующих событиях/снимках кроме
  `omitempty` (`todos`, `jobs`, `persistentShell` в настройках); новые
  маршруты аддитивны.

**Важно про миграции**: единственная новая миграция PLAN3 —
`0056_native_runtime_settings_persistent_shell.sql` (номер после PLAN1
0053/0054 и PLAN2 0055; согласовать при мерже). Todos хранятся в JSON
`native_conversations`, goals/schedules — в существующих таблицах, jobs — в
памяти; отдельные таблицы не нужны.

## Этапы реализации

Каждый этап начинается с падающего теста (TDD), заканчивается зелёными
целевыми тестами и не ломает существующие сценарии.

### 1. Домен, события и проекции сессии

- Тесты: `domain/todo_test.go` (валидация списка/дубликатов/лимитов/статусов/
  in_progress), `domain/job_test.go` (`Job.Valid`), `domain/session_test.go`
  (snapshot с `Todos`/`Jobs`, JSON omitempty), `domain/event_test.go`
  (`EventTodo`/`EventJobs` valid/invalid), `app/manager_test.go`
  (`EventTodo`/`EventJobs` → `session.state`, restore todos из
  `NativeGoalReader`), `sqlite/conversations_test.go` (`LoadTodos`), fork
  очищает todos.
- Реализовать типы/события/поля Session/Manager/Store без UI и инструментов.
- Готово, когда: доменные/менеджер/sqlite-тесты зелёные, старые снимки и
  события читаются без изменений, JSON-совместимость подтверждена golden'ом.

### 2. Таймауты инструментов и repeat-tool-reminder

- Тесты: `app/native_timeout_test.go` (общий timeout срабатывает, ошибка
  `tool call timed out after …`, отмена хода не маскируется, approval не
  входит, hooks/after вызываются, инструмент без Timeout не затронут, bash
  сохраняет свой текст/exit code); `app/native_repeat_test.go`
  (канонизация JSON с порядком ключей/числами, пороги 3/5/8, exclude
  прозрачен, restartAfter только успешный, denied/unknown считаются, новый
  user-ввод сбрасывает, compaction не сбрасывает, превью аргументов
  ограничено, субагенты/рантаймы независимы, reminder в истории и item,
  race при параллельных вызовах).
- Реализовать `Tool.Timeout` (в PLAN1-контракте) + обёртку в `NativeRuntime`,
  `native_repeat.go` и вставку reminder после пакета tool results; добавить
  таймауты локальным инструментам.
- Готово, когда: `go test -race ./internal/app/...` зелёный; при отсутствии
  повторов и Timeout поведение runtime не меняется (характеризующий тест).

### 3. `todo_write`, проекция, UI и напоминания

- Тесты: `app/native_todo_test.go` (валидация аргументов/дубликатов/
  in_progress/пустой список, `Conversation.Todos` persist/resume/fork,
  событие/снимок, интервал напоминаний 20, excerpt центр на первом
  незавершённом, пустой/все completed отключают, todo_write сбрасывает,
  read-only разрешает, субагент имеет свой список); `nativetools/tools_test.go`
  golden обновление набора инструментов; Vitest `NativeTodo.test.tsx`/
  `api.test.ts`/`Chat.test.tsx` (отображение, счётчики, read-only,
  сворачивание, мобильный вид); Playwright `native-todo.spec.ts` (fake
  provider вызывает `todo_write`, UI показывает список после ответа и после
  reload, обновление во втором ходе, очистка `todos:[]`).
- Реализовать `native_todo.go`, `ReportTodos`, restore, UI `NativeTodo.tsx`,
  prompt-строку, обновить tool sets/System prompt.
- Готово, когда: Go race + Vitest + `native-todo.spec.ts` зелёные,
  покрытие `src/lib`/`src/stores` и карточек запросов ≥ 80%, существующий
  `update_plan`/handoff/compaction не изменились.

### 4. Модельные инструменты целей

- Тесты: `app/native_goal_tools_test.go` (get null/active, create при
  существующей цели ошибка, budget 0/negative/overflow, edit active/complete,
  pause/resume/budgetLimited, clear, запрет complete/blocked, authority:
  human/OriginScheduled/auto-review/background notice/субагент, approval и
  read-only блокируют мутации, permission Deny/Ask, `EventGoal`/snapshot,
  `TurnResult.Goal`); HTTP не меняется (регресс `native_goal_test.go`);
  Playwright `native-goal-tools.spec.ts` (tools видны в `body.tools` root и
  нет у субагента, создание через approval, goal strip обновляется,
  pause/update budget, scheduled-run не может менять).
- Реализовать `native_goal_tools.go`, direct-human tracking в runtime,
  общий helper применения goal-команд, инструкции/описание инструментов.
- Готово, когда: тесты зелёные под `-race`, существующие `/goal`/UI/
  scheduled-goal сценарии не деградировали.

### 5. Модельные инструменты расписаний

- Тесты: `app/native_schedule_tools_test.go` (list/view/create целью
  this_session/new_session/chat-ошибка, goal+budget, enabled/pause/resume/
  delete, validation cron/once/DST/model, loop-задача read-only ошибка,
  expectedRevision/конфликт без изменений, authority human/scheduled/
  auto-review/background/субагент, approval/read-only/permission rules,
  удаление отменяет queued scheduled message); `sqlite/scheduled_tasks_test.go`
  (SaveExpected/DeleteExpected race-guard), HTTP regression; Vitest типы;
  Playwright `native-schedule-tools.spec.ts` (создание через approval,
  задача видна в `/api/scheduled-tasks` и UI Scheduled tasks, pause/resume/
  delete, subagent denied, loop-задача отклонена).
- Реализовать `native_schedule_tools.go`, `ScheduledTasks.Get/SaveExpected/
  DeleteExpected`, wire `nativeFactory.Schedules`, инструкции.
- Готово, когда: Go race + HTTP/SQLite + Playwright зелёные, существующие
  `scheduled_tasks_test.go`, loops, cleanup не изменились.

### 6. Фоновые jobs

- Тесты: `app/native_jobs_test.go` (owner fence, лимит 10, id формат,
  ring/overflow/spill note, Output дельта/повтор/пустой, wait таймаут/
  steering yield/settlement, Kill идемпотентен/stopping/terminal, settle
  first-wins, notice inline>2048, busy steer/idle send/stopped/closed,
  model-killed подавляет notice, model-collected ожиданием подавляет,
  background count 0→1→0 и очередь не доставляет, CloseOwner/CloseAll
  убивает процесс, race); `nativetools/tools_test.go` (bash background схема/
  запуск/approval/read-only отказ/timeout/spill/без утечки pgroup);
  HTTP cancel (`sessions_test.go`/`native_jobs_test.go`, auth/404/чужой
  owner); Vitest `NativeJobsStrip.test.tsx`/`api.test.ts`; Playwright
  `native-jobs.spec.ts` (fake provider запускает `bash background`,
  UI показывает running, `job_output(wait)`, `job_kill`, completion notice
  при idle, Cancel из UI, после reload/рестарта сервера нет running).
- Реализовать `NativeJobs`, `JobSink`, nativetools background-ветку,
  core-tools `job_*`, Factory owner hooks/доставку/инструкции, HTTP/UI,
  cleanup.
- Готово, когда: unit/race/HTTP/Vitest/Playwright зелёные; foreground
  `bash`, background subagents и очередь не изменились.

### 7. Persistent shell и настройка

- Тесты: `nativetools/persistent_shell_test.go` (cwd/env/functions persist,
  multiline/кавычки/heredoc, exit reset, non-zero exit code, timeout reset и
  kill группы, cancel/ctx reset, stdin `/dev/null` (`cat` не ест поток),
  marker nonce/вывод с маркером в тексте, output bounds/spill UTF-8,
  read-only никогда не persistent, выключение настройки/Close убивает shell,
  последовательные/конкурентные вызовы serialize, race); `app/
  native_runtime_settings_test.go` + `sqlite` (миграция 0056: fresh/upgrade
  с 0055, default false, сохранение); HTTP settings (GET/PUT, omitted
  `persistentShell` не сбрасывает, валидация); `nativetools` интеграция с
  factory (`Write`→`Close`→`OnClose`); Vitest `NativeRuntimeSettings.test.tsx`
  (чекбокс/сохранение/hint); Playwright `native-persistent-shell.spec.ts`
  (включить в настройках, два bash-вызова делят cwd/env, exit/сброс, после
  выключения — одноразовый, read-only sandbox по-прежнему работает).
- Реализовать `persistent_shell.go`, настройку/миграцию 0056/API/UI,
  подключение в `nativetools.Tools`/`Factory`, документацию.
- Готово, когда: все тесты зелёные под `-race`, при выключенной настройке
  (default) существующие bash-тесты и e2e проходят без изменений.

### 8. E2E, документация, итоговая проверка

- Дополнить Playwright-сценарии/фикстуру `e2e/fixtures/native-provider.mjs`
  сценариями jobs/persistent shell/todo/goal/schedule/repeat (детерминированно,
  без реальной сети/подписок); убедиться, что существующие `native*.spec.ts`,
  `complete.spec.ts`, `hooks.spec.ts`, `native-review*.spec.ts` зелёные.
- Обновить `docs/native-runtime.md`: разделы про jobs (id, лимиты, вывод,
  доставка, отсутствие restart-survival), persistent shell (настройка,
  reset, безопасность, read-only), таймауты, repeat-reminder, todo_write
  (UI/напоминания), модельные goal/schedule tools (схемы, authority, права,
  loop-задачи), обновление `docs/native-openchamber-parity.md` при
  необходимости.
- Запустить `make check` (линтеры, Go race, coverage gate, tsc, полный
  Playwright) и целевые наборы; обновить golden-набор инструментов Native
  осознанно (новые группы/имена в `default`, PLAN1/PLAN2 golden).

## TDD-план

- **Unit/race (Go)**:
  - `domain`: `TodoItem`/`ValidateTodos`, `Job`, события `EventTodo`/
    `EventJobs`, snapshot omitempty, без I/O/внешних пакетов.
  - `app`: `NativeJobs` (все операции/race/лимиты/вывод/уведомления/
    teardown), `native_repeat` (канонизация/пороги/исключения/reset/
    race), `native_todo` (валидация/reminder/restore), `native_goal_tools`
    (authority/actions/approval/read-only/errors), `native_schedule_tools`
    (targets/validation/loop/revision/authority), `native_runtime` (timeouts
    + cause/отмена/approval, hooks interaction, direct-human, reminder
    injection, `EventTodo`/`EventJobs`, `TurnResult.Goal`), `Manager`
    (`EventTodo`/`EventJobs`, restore, delete/close cleanup),
    `NativeRuntimeSettings`.
  - `nativetools`: persistent shell (протокол, reset, timeout, cancel,
    output, stdin, race), `bash background`/timeout/approval, golden
    `TestAdvertisedToolsHaveValidSchemasAndPermissionPolicy`.
  - `sqlite`: `LoadTodos`, миграция 0056 fresh/upgrade с 0055, `SaveExpected`/
    `DeleteExpected`/`Get`/`LoadPersistentShell`; существующие
    `migrations_test.go`, `scheduled_tasks_test.go`.
  - `http`: settings persistentShell (GET/PUT/omit), job cancel (auth/owner/
    404), регрессы goal/scheduled/queue.
- **Contract**:
  - `apptest`-контракты существующих репозиториев не ломаются; добавить
    контракт/тесты для `NativeRuntimeSettingsRepo` (persistentShell) и
    `NativeJobs` (in-memory) при необходимости.
  - `internal/adapters/*/runtime_contract_test.go` — регрессионный барьер;
    golden набора инструментов Native при пустом preset (обновить на новые
    tools один раз, зафиксировать, что при выключенном persistent shell и
    без background вызовы `bash` совпадают с прежними).
- **Vitest**:
  - `api.test.ts` (типы `TodoItem`/`Job`, cancelNativeJob,
    persistentShell в настройках), `NativeTodo.test.tsx`, `NativeJobsStrip.
    test.tsx`, `NativeRuntimeSettings.test.tsx`, `Chat.test.tsx` (снимок с
    todos/jobs), `settingsCatalog` при добавлении пунктов; порог ≥ 80%
    строк/ветвей для `src/stores`, `src/lib` и карточек запросов.
- **Playwright** (fake CLI/`native-provider.mjs`, без реальной сети):
  - `native-jobs.spec.ts`, `native-persistent-shell.spec.ts`,
    `native-todo.spec.ts`, `native-goal-tools.spec.ts`,
    `native-schedule-tools.spec.ts`, `native-repeat-reminder.spec.ts`
    (повтор одного `read`/инструмента 3 раза → reminder в транскрипте и
    следующем запросе; новый user-turn сбрасывает);
  - существующие `native.spec.ts`, `native-*.spec.ts`, `complete.spec.ts`,
    `hooks.spec.ts` остаются зелёными; миграции/рестарт проверяются
    перезапуском сервера в e2e (jobs после рестарта не running, persistent
    shell настройка сохранилась).
- **Правило**: тест пишется до кода; каждое пользовательское изменение
  (jobs, persistent shell, todo UI, модельные цели/расписания) имеет минимум
  один e2e-сценарий по AGENTS.md; небольшие изменения проверяются целевыми
  Go/Vitest/Playwright-спеками, крупные — `make check`.

## Риски, edge cases, миграции, обратная совместимость

- **Jobs — процессы и владение**:
  - kill только своей группы процессов (`Setpgid` + `SIGKILL -pid`), иначе
    возможны чужие/осиротевшие процессы; при `Close`/удалении сессии/
    остановке сервера — `CloseOwner`/`CloseAll` с ограниченным ожиданием,
    чтобы shutdown не зависал; `WaitDelay`/повторный Wait;
  - owner fence обязателен: id предсказуем, чужие/закрытые сессии получают
    ошибку; субагентские jobs не видны родителю и наоборот; удаление сессии
    убивает её jobs;
  - гонки `settle`/`Kill`/`CloseOwner`/`Output(wait)` — first-wins, один
    `done`/`finish` на job, waiters освобождаются ровно один раз, race-тесты;
  - уведомления не должны будить остановленный/удалённый/закрытый владелец,
    не должны дублироваться после успешного `job_output(wait)`/`job_kill`
    модели; при busy-ходе steering-with-notice не получает direct-human;
    `TrackBackgroundTask` не должен «залипнуть» при ошибке доставки;
  - вывод: кольцо/спилл bounded, UTF-8-границы, пометка о потере префикса,
    spill-файлы в `outputs/<session>` удаляются существующим `SessionFiles`;
  - после жёсткого падения процесса дочерние процессы ОС могут остаться
    (как у текущего bash); не обещать durability/restart; в v1 jobs живут
    только в процессе.
- **Persistent shell**:
  - state/секреты переживают вызовы — документировать; не использовать в
    read-only/review, сбрасывать при выключении настройки/смене режима;
  - reset при любом сомнительном состоянии: exit, timeout, cancel, EOF,
    ошибка записи/запуска; не пытаться «починить» shell;
  - чтение stdin команды перенаправлено на `/dev/null`, чтобы не съесть
    поток команд/маркеры; `eval` с nonce-маркерами, экранирование `$'…'`,
    запрет NUL; `stderr` в тот же pipe; вывод вне маркеров (фоновый `&`
    внутри persistent shell) не попадает в результат, но может появиться в
    следующей команде — документировать и рекомендовать background jobs;
  - таймаут/отмена убивают группу процессов; `Close`/`Tools.Close`
    идемпотентны, вызываются PLAN1-агрегатом/factory OnClose; race-тесты
    последовательных и параллельных вызовов;
  - при выключенной настройке поведение `bash` побайтно прежнее (тесты/
    e2e не меняются).
- **Таймауты**:
  - кооперативность: игнорирующий ctx инструмент не прерывается — это
    задокументированный предел; shell/job сами убивают процессы;
  - отличать наш таймаут от отмены хода/интерrupt (cause/флаг), не менять
    текст ошибок `bash`/web/MCP; approval-время не входит в лимит; hooks
    `tool.after` выполняются; item помечается failed, результат коммитится
    в историю до следующего шага;
  - слишком маленький таймаут на локальных инструментах может резать
    большие `find`/`grep` — 60 с с запасом при существующих лимитах 10k
    файлов/64 KB; при жалобах легко поднять/вынести в настройки.
- **repeat-tool-reminder**:
  - только точные повторы (порядок ключей нормализуется, числа — по
    литералу); ложные срабатывания на легитимных ожиданиях предотвращаются
    `restartAfter`/`exclude`; advisory, никогда не блокирует;
  - denied/unknown вызовы считаются (зацикленный запрет — тоже цикл);
    новый user-ввод сбрасывает, compaction/reminder chain не сбрасывает;
    per-runtime память, после рестарта цепочка новая; превью аргументов
    ограничено, не логировать новые секреты (аргументы уже в истории);
  - reminder как user-message может влиять на модели, ожидающие только
    tool messages, — тесты с fake/OpenAI-форматами; текст явно помечен как
    system-reminder.
- **todo_write**:
  - валидация до записи: дубликаты, пустые, >1 in_progress, лимиты;
    пустой список — очистка; хранение в JSON conversation ограничено
    (≤ 50 × 500 рун), fork очищает; восстановление до рантайма через
    `LoadTodos`, после `ReportTodos` проекция совпадает;
  - напоминания не блокируют/не сертят завершение; после compaction
    счётчик может сброситься (принято); `update_plan` и `todo_write`
    сосуществуют, prompt не путает модели (явные роли: план хода vs
    сессионный список); UI read-only, список принадлежит агенту;
  - `todo_write` в read-only разрешён; permission rules Deny/Ask работают;
    снимок `todos` аддитивен (`omitempty`), старые клиенты его игнорируют.
- **Goal tools**:
  - модель не может объявить `complete`/`blocked` — только аудитор;
    `resume`/`create`/`edit`/`pause`/`clear` требуют direct-human, поэтому
    scheduled-run/auto-review/background notice/субагент не могут
    самозапустить или изменить цель; approval + permission rules + read-only
    дают второй барьер; конфликтов с `/goal`-steering нет (границы шагов,
    единый `Conversation.Goal`, события `ReportGoal`);
  - бюджет: отрицательные/переполнение отклоняются; `resume` при
    исчерпанном бюджете требует сначала `edit` с большим бюджетом; ошибки
    валидации — обычный текст модели; `TurnResult.Goal` и UI-строка
    обновляются через существующий `EventGoal`.
- **Schedule tools**:
  - модель работает только с существующим `ScheduledTasks` (одни и те же
    валидация времени/DST/цели/очереди/cleanup); loop-задачи read-only
    (`errLoopSource`), их редактируют только файл/UI; удаление отменяет
    queued scheduled messages существующим SQL; `expectedRevision` +
    `SaveExpected`/`DeleteExpected` защищают от гонки с UI;
  - target v1 ограничен `this_session`/`new_session`; новые сессии из чата
    отклоняются; `RunInWorktree`/произвольный `TargetSessionID` через модель
    не выставляются (UI/API сохраняют); direct-human + approval + запрет
    субагентам; секретов в ответах нет; ошибки — короткие коды/тексты.
- **Миграции и совместимость**:
  - `0056` только добавляет колонку с `DEFAULT 0`; свежая БД и апгрейд с
    0055 тестируются; старые сессии/Native conversations без `Todos` дают
    пустой список; `native_runtime_settings` GET/PUT без `persistentShell`
    не сбрасывает новое значение (указатель/частичное обновление);
  - новые tools добавляются в `default` tool set → golden/характеризующие
    тесты набора инструментов и `body.tools` в e2e обновляются осознанно
    (PLAN1/PLAN2 уже меняют golden); при выключенной настройке persistent
    shell и без `background` поведение `bash` прежнее; существующие
    `/goal`, schedule UI/API, message queue, background subagents и
    `update_plan` не меняют контрактов;
  - новые поля событий/снимков — `omitempty`; неизвестные старым клиентам
    поля игнорируются; `EventGoal`/`EventBackgroundWork` не меняются;
    `NativeJobs`/persistent shell не требуют новых таблиц;
  - конфигурация `NativeRuntimeSettings` singleton: миграция/репозиторий
    обновляются синхронно с DTO HTTP/UI.
- **Конкурентность/производительность**:
  - `NativeJobs` — мьютекс на реестр, отдельный на кольцо/ожидания;
    `Output(wait)` не держит мьютекс реестра во время ожидания; idempotent
    settle; race-тесты обязательны;
  - persistent shell сериализует команды на агента; чтение потока — одна
    горутина на shell, без busy-loop; маркеры парсятся инкрементально;
  - reminder/todo/goal/schedule — быстрые операции на turn-горутине; никаких
    фоновых сетевых/дисковых циклов сверх существующих.

## Открытые вопросы, зависимости и оценка сложности

### Открытые вопросы

1. **Persistent shell по умолчанию**: план предлагает opt-in (default
   false) ради обратной совместимости; включать ли по умолчанию для новых
   установок/сессий или сделать полем preset PLAN1?
2. **Jobs и перезапуск**: достаточно ли процесс-локальных jobs (как dsh
   `jobs-local`) или нужны durable jobs/tmux-переживание рестарта? План v1 —
   без переживания; интерфейс `NativeJobs` позволит позже добавить backend.
3. **Единый реестр с субагентами**: стоит ли позже перевести background
   subagents на `NativeJobs` (единые `job_output/job_kill` вместо
   `wait_agent/stop_agent`)? В v1 отдельно, чтобы не ломать существующие
   тесты/контракты и семантику `spawn_agent`/`reportToParent`.
4. **Имя флага фонового bash**: `background: true` (план) или
   `run_in_background` (как у Claude-адаптера)? Схема `bash` наша, но
   единообразие с Claude может быть удобнее модели.
5. **`todo_write` vs `update_plan`**: оставлять оба (план v1: `update_plan`
   — план хода/compaction/handoff, `todo_write` — сессионный список) или
   позже объединить/сделать `update_plan` алиасом? Также: сбрасывать ли UI
   checklist в начале нового хода (как dsh `todos` projection) или держать
   до явной очистки/замены (план v1 — держать)?
6. **Порог напоминаний todo и repeat-reminder**: константы 20 шагов и
   `[3,5,8]` достаточны или нужны настройки в `NativeRuntimeSettings`/UI?
7. **Goal tools**: разрешать ли модели `complete`/`blocked` при прямом
   человеческом ходе (в дополнение к аудитору) или оставить вердикт только
   аудитору (план v1 — только аудитор)? Нужны ли revision/id у `Goal` для
   оптимистичных проверок (сейчас одна цель на сессию, мутации
   сериализованы ходом)?
8. **Schedule tools**: нужны ли модели `target: existing_session` и
   `new_worktree`/`RunInWorktree`, а также исключение, позволяющее
   запущенному scheduled task pauses/delete самого себя при прежней
   авторизации? План v1 — `this_session`/`new_session` и только
   direct-human.
9. **General timeout**: нужен ли глобальный дефолтный таймаут инструмента
   в настройках (сейчас только объявленные на инструмент 30/60 с и
   self-managed исключения)? Какой дефолт безопасен для медленных
   `find`/`grep`/MCP?
10. **UI jobs/schedule**: достаточно ли strip с Cancel для jobs и
    существующего UI Scheduled tasks (обновляется при открытии), или нужны
    live-обновления списка расписаний по `session.state`/SSE?
11. **Owner/итог для jobs-уведомлений**: нужно ли ограничивать цепочку
    wake-up (как `maxConsecutiveWakes` в dsh), чтобы фоновые jobs не будили
    idle-сессию бесконечно? В v1 — без ограничения (как background
    subagents сейчас), можно добавить позже.

### Зависимости

- **PLAN1 (обязательно)**: `Tool`-контракт и `Tool.Timeout`, tool sets/
  `ToolPolicy` для новых групп, hooks/lifecycle (для permission/hook
  интеграции core-tools и `ask_user`/`update_plan`), `io.Closer`-агрегация
  (persistent shell/jobs cleanup), `ToolBuild`/фабрика для передачи
  `Jobs`/`PersistentShell`/`Schedules`.
- **PLAN2**: новые инструменты и их группы/таймауты (`web_*`, `skill`,
  `read_image`, `apply_patch`) входят в обновляемые tool sets/golden;
  `nettools` таймауты остаются self-managed; `read_image`/`apply_patch`
  получают общий 60 с wrapper PLAN3.
- **Внутренние зависимости**: `NativeJobs` опирается на существующие
  `TrackBackgroundTask`/`SendBackgroundResult`/`SteerWithNotice` и
  `SessionFiles` cleanup; schedule tools — на `ScheduledTasks` +
  `MessageQueue`; goal tools — на `domain.Goal`/`ReportGoal`; todo — на
  `Conversation`/`NativeGoalReader`; persistent shell — на
  `nativetools.shellOutput` и настройки singleton.
- **Внешние зависимости**: новых нет. `os/exec`, `syscall`, `encoding/json`,
  `golang.org/x/sys/unix` уже используются; PTY/новые npm-пакеты не нужны.
- **Миграция**: `0056_native_runtime_settings_persistent_shell.sql` (после
  PLAN1/PLAN2; номер согласовать при мерже).

### Оценка сложности

| Часть | Сложность | Комментарий |
|---|---|---|
| Домен/события/проекции/manager restore | S | небольшие типы, одно событие-проекция, JSON conversation |
| Таймауты инструментов | S/M | контракт PLAN1 + классификация cause, без нового I/O |
| repeat-tool-reminder | S/M | канонизация JSON, состояние на горутине, тесты порогов |
| `todo_write` + reminders + UI | M | tool + persist/restore + напоминания + панель |
| Модельные goal tools | M | authority/direct-human, интеграция с существующим goal-циклом |
| Модельные schedule tools | M | маппинг на `ScheduledTasks`, revision-защита, loop/limit |
| Фоновые jobs | L | реестр, owner hooks, процессы/pgroup, вывод, доставка/очередь, UI/HTTP, teardown |
| Persistent shell | M | пайпы/маркеры/reset/таймауты, настройка+миграция, безопасность |
| E2E/документация/полный прогон | M | 6 новых Playwright-сценариев + регрессии `make check` |

Общая сложность пункта 3: **L** (много самостоятельных, но хорошо
изолированных частей; ядро цикла Native не переписывается, новые сущности
переиспользуют существующие `Goal`, `ScheduledTasks`, `MessageQueue`,
`EventBus`, `shellOutput`, item/session snapshot и UI-паттерны). Порядок
реализации: 1–2 (фундамент) → 3–5 (инструменты состояния) → 6–7 (jobs и
persistent shell) → 8 (e2e/документация), каждый этап — через TDD.
