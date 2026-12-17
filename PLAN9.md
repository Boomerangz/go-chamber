# PLAN9 — Настройка моделей Native

Связь с [PLAN.md](PLAN.md): пункт 9 макроплана, приоритет P2, зависимостей нет.
План опирается на текущий код go-chamber (`domain → app → adapters`, один
Go-бинарник, встроенный фронтенд, SQLite, TDD и обязательные e2e-сценарии).
С [PLAN1.md](PLAN1.md) не пересекается по данным: PLAN1 явно исключает
модель/effort/permission mode из preset, поэтому модельные профили живут здесь,
а не в agent preset.

Локальная копия dsh (`llm-retry`, `settings`, `credentials`, `providers.md`) в
окружении не найдена; использованы только идеи уровня подхода (bounded retry с
backoff/`Retry-After`, write-only credential UX), а решения приняты под текущие
OpenRouter/Codex Native и существующие Go-порты.

## Цель и границы

Цель — сделать Native удобным и предсказуемым в трёх местах:

1. **Retry-политика Native-запросов**: ограниченные повторы только безопасных
   ошибок до начала SSE-потока, с backoff/jitter, уважением `Retry-After` и
   отменой по контексту, без двойного счёта usage и без повторного выполнения
   tool calls.
2. **Модельные профили и дефолты**: именованные профили
   `{model, effort, stepLimit}` и области по умолчанию (personal, project,
   chat) с явным приоритетом, применением к новым сессиям и сессиям Native,
   fallback при удалённой из каталога модели.
3. **Write-only управление существующими credentials Native**: просмотр статуса,
   замена/очистка OpenRouter API key и подключение/отключение Codex OAuth из UI
   без показа секрета; атомарное хранение в data-dir и явная миграция
   env/legacy-файла в managed-хранилище.

### Что явно не входит

- Другие LLM-провайдеры и протоколы (Anthropic, Gemini и т. п.). Остаются
  только существующие `Wire`: `chat-completions`, `responses`,
  `codex-responses`, `openrouter` и только провайдеры `codex` и `openrouter`.
- Настройка произвольных endpoint URL, ключей других провайдеров, прокси и
  кастомных заголовков из UI.
- Desktop, i18n, TTS/voice, IM-коннекторы, LiveShare, SSH, marketplace,
  sandbox, browser-use, computer-use.
- Изменение device OAuth flow Codex (`Begin`/`Complete`, polling, code expiry)
  и чтение `~/.codex/auth.json` или других чужих credential-файлов.
- Автоматическое удаление внешних env/файлов пользователя, в которых лежит
  ключ OpenRouter.
- Автоматическая смена модели у уже закреплённой сессии при удалении модели из
  каталога (сохраняется текущее правило: сессия требует нового явного выбора).

## Текущее состояние по коду

### Credentials Native

- `cmd/go-chamber/main.go`:
  - `-native-openrouter-key-file <path>` задаёт `openai.KeyFile`; иначе берётся
    `OPENROUTER_API_KEY` из окружения (`openai.StaticCredentials`). Если нет ни
    того, ни другого, провайдер `openrouter` вообще не добавляется в
    `native.Provider` map.
  - Codex всегда регистрируется как провайдер `codex` с `openai.CodexAuth`;
    путь `-native-codex-auth` или по умолчанию `<data>/native/codex.json`.
  - `openai.NativeAccounts{Auth: nativeAuth, OpenRouter: routerCredentials,
    Context: ctx, OnLogin: nativeFactory.InvalidateModels}`.
  - `-native-codex-url` и `-native-openrouter-url` меняют endpoint только на
    уровне запуска.
- `internal/adapters/openai/keyfile.go`: `KeyFile.Credential` читает plain key,
  dotenv-строку `OPENROUTER_API_KEY=...` или OpenCode `auth.json`
  (`{"openrouter":{"type":"api","key":"..."}}`), без исполнения shell; ошибки
  не содержат секрет.
- `internal/adapters/openai/codex_auth.go`: собственный device OAuth; файл
  кредитных данных (0600) создаётся через temp+fsync+rename; refresh
  сериализован межпроцессной блокировкой `.lock` (`flock`) и выполняется при
  expiry ≤ 1 минуты; `tokenAccount` извлекает `chatgpt_account_id` из JWT.
  `ErrNotLoggedIn` возвращается, если файла нет.
- `internal/adapters/openai/accounts.go`: `NativeAccounts.Account` отдаёт
  `AccountInfo{Agent: native, AuthMode: "Codex subscription", LoggedIn (только
  Codex), Providers: ["openrouter"]/["codex"]}`; `StartLogin` запускает
  device OAuth в фоне и вызывает `OnLogin` при успехе. Отдельного logout,
  статуса OpenRouter key и записи key из UI нет.
- В `internal/adapters/openai/client.go` source для `ModelReplay` —
  `sha256(wire + endpoint + model + identity)`, где identity = `AccountID` для
  Codex или сам token для OpenRouter. Значит, замена ключа меняет source; старый
  replay после замены сейчас приведёт к ошибке
  `"model replay belongs to a different endpoint, model or account"`.

### HTTP/запросы к модели и каталог

- `internal/adapters/openai/client.go`: `Client.Stream` делает ровно один
  HTTP-запрос; при не-200 возвращает `HTTPError{Status}` без тела; редиректы
  запрещены; `ctx` отменяет запрос; при ошибке возвращает частичный
  `result.Usage`; consumer/SSE ошибки после начала потока не повторяются.
- Автоматических retry нет нигде. `docs/native-runtime.md` прямо фиксирует
  «Не реализованы автоматические retries», а
  `TestNoAutomaticRetriesAndNoErrorBodySecrets` проверяет один вызов для
  401/429/503.
- `internal/adapters/openai/models.go`: `ListModels` без retry (30s timeout,
  redirect off); каталог кэшируется в `native.Factory` в памяти, per-provider
  `app.ModelCache`: TTL 15 минут, объединение одновременных запросов, stale
  snapshot при ошибке, повторная попытка через минуту, ручной `refresh`.
- `internal/adapters/native/factory.go`:
  - `Providers map[string]Provider` фиксирован при старте; `profileClient`
    разбирает `provider:model`, `Factory.ModelClient` оборачивается
    `NativeUsage.Meter`.
  - `Models` сортирует провайдеров, добавляет префикс `name + ":"`, возвращает
    `ModelInfo` с `Stale`, `CatalogUpdatedAt`, `Provider`.
  - `Start` берёт `req.Model`, для passive — `conversation.Model`, иначе
    `models[0].ID`; проверяет, что провайдер есть в map; если свежий каталог
    провайдера успешно получен и модели в нём нет — ошибка
    `"selected model is no longer listed; choose another model"`. При смене
    модели очищает `Replay` у истории.
- `internal/app/native_runtime.go`: `runTurn` каждый шаг вызывает `infer`;
  лимит шагов читается из `LoadTurnStepLimit(ctx)` на каждый ход (глобальная
  настройка). `r.stream` (`native_goal.go`) накапливает usage
  `Conversation.Usage`, `Goal.Spend`, а `NativeUsage.Meter` пишет usage в
  SQLite один раз на вызов `Stream`.
- `internal/app/native_goal.go`: аудитор `/goal` использует `GoalAuditor`
  (флаг `-native-goal-auditor` или модель сессии), effort сбрасывается.
  `native_compaction.go` использует модель сессии; `native_turn_model.go`
  валидирует model/effort для очереди сообщений и scheduled tasks.

### Модели, defaults и настройки

- `internal/domain/session.go`: `Session`/`SessionSnapshot` хранят `Model` и
  `Effort`; `Conversation` (`domain/model.go`) хранит `Model`, `Effort`;
  `ValidateModelChoice` проверяет только форму строк. `StepLimit` в session и
  conversation отсутствует.
- `internal/app/chat_defaults.go`: один глобальный singleton
  `ChatDefaults{Agent, Model, Effort}` в SQLite (`chat_defaults`, миграция
  0037). `GetChatDefaults` при пустом агенте выбирает первый найденный CLI;
  `SetChatDefaults` проверяет форму; используется `CreateChat` и
  `LaunchScheduledTask`. Per-project/personal Native defaults и именованных
  профилей нет.
- `internal/app/native_runtime_settings.go` + SQLite
  `native_runtime_settings` (миграция 0051): только `TurnStepLimit` (1–1000,
  default 100). HTTP `GET/PUT /api/settings/native`. Retry-настройки нет.
- Фронтенд: `SettingsPages.tsx` — «Chat defaults» (`ChatDefaultsSettings.tsx`),
  «Maximum steps per turn» (`NativeRuntimeSettings.tsx`), «Accounts & usage»;
  `NewSessionDialog.tsx` читает `GET /api/settings/chats` только для чатов;
  `stores/session.ts` хранит в `localStorage` последние `gc.lastModel`,
  `gc.lastChatEffort`, `gc.lastPermissionMode`; `ModelPicker.tsx` показывает
  каталог с поиском/effort/refresh и «Default», но не профили.
- `AccountPanel.tsx`: для Native показывает `Providers: ...` и кнопку
  **Connect Codex subscription to Native** с device-code polling; OpenRouter key
  вводить нельзя, disconnect/замена не предусмотрены. `docs/native-runtime.md`
  подтверждает: «UI подключения ещё не реализован».

## Детальный дизайн

### 1. Retry-политика Native-запросов

Реализация — внутри `openai.Client.Stream` (транспортный адаптер), потому что
только он знает HTTP status, заголовки, момент начала SSE и границу
`emit`/tool-call. `NativeRuntime` и `app` не должны повторять запросы
самостоятельно: иначе возможны дубли событий, двойной usage и повторные
tool-call решения.

**Область применения.** Только inference `Client.Stream` (Chat Completions,
Responses, Codex Responses, OpenRouter). Не применяется к `ListModels`
(у каталога свой `ModelCache` backoff и ручной refresh), к OAuth-запросам
`CodexAuth` и к `CodexAuth.Credential`/refresh.

**Что повторяется:**

| Ситуация | Retry | Условие |
|---|---|---|
| HTTP 408, 429, 500, 502, 503, 504, 529 | да | только до чтения тела/начала SSE и если остались попытки |
| Транспортная ошибка при подключении (dial/DNS/TLS handshake) | да | запрос ещё не записан на wire; `ctx.Err() == nil` |
| Транспортная ошибка/обрыв после записи запроса, но без ответа | нет | провайдер мог принять запрос и списать usage; неопределённый исход |
| HTTP 400, 401, 403, 404, 405, 409, 413, 422, 3xx и прочие 4xx | нет | ошибка запроса/прав; нужен выбор модели/credential |
| HTTP 200 с неверным Content-Type или ошибка внутри SSE | нет | ответ уже начат; нельзя гарантировать отсутствие частичного вывода/списания |
| Ошибка consumer `emit`, отмена `ctx`, `Interrupt` | нет | немедленный возврат `ctx.Err()`/ошибки consumer |
| Ошибка чтения credential или refresh | нет | `"openrouter API key required"` / `"codex subscription login required"` / ошибка файла |

Чтобы отличить «запрос ещё не записан» от «запрос мог дойти», на каждую
попытку вешается `httptrace.ClientTrace` (`WroteRequest`); это стандартная
библиотека, без новых зависимостей. HTTP-статус, полученный до SSE, уже
означает, что сервер ответил отказом и стрим не начат.

**Лимиты и backoff.**

- Число попыток: `MaxAttempts` от 1 до 5, по умолчанию 3 (1 = retry
  выключен). Значение — новая настройка `retryMaxAttempts` в
  `native_runtime_settings` (миграция), читается на каждый `Stream` через
  callback в `Client` (аналогично `LoadTurnStepLimit`); ошибка чтения настройки
  не ломает ход — используется 3.
- Базовая задержка 500 ms, множитель 2, потолок одной задержки 8 s, общий
  потолок ожидания попыток 30 s. Equal jitter: `sleep = d/2 + rand[0..d/2]`
  (не нулевая задержка и не синхронный шторм нескольких сессий/субагентов).
- `Retry-After` (только для 429/503): поддержать целые секунды и HTTP-date
  (`http.ParseTime`), считать относительно текущего времени; если значение
  больше потолка 30 s — не спать, сразу вернуть `HTTPError{Status}`. Если
  заголовок некорректен — использовать обычный backoff. `Retry-After: 0`
  означает немедленную попытку.
- Ожидание — через существующий `waitContext` (уже есть в пакете `openai`),
  поэтому отмена во время backoff прекращает turn сразу и не делает новую
  попытку.
- Частичные попытки не порождают событий `EventTextDelta`/`EventItemUpdated`:
  `emit` вызывается только после получения 200 и начала чтения SSE.

**Usage, счёт и идемпотентность.**

- Повторы происходят только там, где тело ответа ещё не читалось и usage не
  был получен. `Stream` возвращает usage только финальной/частично
  прочитанной последней попытки; `NativeUsage.Meter` остаётся внешним
  обёрткой над `Client` и пишет одну запись на один логический вызов
  (`Requests: 1`), `NativeRuntime.stream` один раз увеличивает
  `Conversation.Usage` и `Goal.Spend`. Двойного счёта за попытки нет.
- Если запрос оборвался внутри SSE после частичного usage, retry нет;
  существующее поведение `TestStreamPreservesReportedUsageOnFailure`
  сохраняется: usage учитывается один раз, tool calls не возвращаются.
- Tool calls исполняются только после успешного финального результата; при
  исчерпании попыток turn получает ошибку без выполнения инструментов.
- Остаточный риск: retry на 429/5xx предполагает, что провайдер не списал
  токены за отклонённый запрос; для транспортных ошибок после записи запроса
  retry сознательно запрещён, чтобы не создавать двойное списание с
  неизвестным исходом.
- Ошибки и логи: `HTTPError` по-прежнему содержит только status (без тела
  ответа, заголовков и секретов); строку ошибки не меняем, чтобы не ломать
  существующие контракты, а число попыток при необходимости можно хранить
  отдельным непечатаемым полем. Никаких `log.Printf` с URL/заголовками/телом в
  адаптере нет.
- Настройка в UI: в `NativeRuntimeSettings.tsx` добавить поле «Max attempts per
  model request» (1–5, default 3); `GET/PUT /api/settings/native` расширяется
  полем `retryMaxAttempts`. Чтобы старые клиенты с телом
  `{"turnStepLimit":250}` продолжали работать, `PUT` принимает
  `retryMaxAttempts` как опциональный `*int` (nil = не менять).

### 2. Модельные профили и дефолты

**Модель данных.**

- `NativeModelProfile` — именованный пресет выбора Native:
  `{id, name, model, effort, stepLimit, preferred}`.
  - `id` — `[a-z0-9_-]{1,32}` (генерируется/задаётся при создании, не меняется);
  - `name` — 1–80 символов;
  - `model` — `provider:model` (проверяется `domain.ValidateModelChoice` и
    наличие провайдера при применении);
  - `effort` — `""` или значение из shape-валидации; пусто = поведение
    «auto/по умолчанию модели»;
  - `stepLimit` — `0` (наследовать глобальный лимит) или 1–1000;
  - `preferred` — bool; помеченные профили идут первыми в списке/пикере. Это
    и есть «preferred models» без отдельной таблицы избранного.
- Профиль — только пресет. При применении к сессии/дефолту его значения
  копируются; последующее изменение или удаление профиля не меняет уже
  существующие сессии и дефолты (нет dangling FK и неожиданного поведения).
- `NativeModelDefault` — выбор `{model, effort, stepLimit}` для области:
  - `personal` (ключ проекта `""`) — общий дефолт Native;
  - `project` (ключ — нормализованный корень проекта) — дефолт проекта;
  - `chat` — существующий singleton `chat_defaults` (не дублируем его),
    расширенный полем `stepLimit`.
- Хранение — SQLite (settings-подобные таблицы, как
  `native_runtime_settings`/`chat_defaults`), не браузерный `localStorage`.

**Приоритеты.**

Для новой Native-сессии:

1. Явные поля запроса (`model`, `effort`, `stepLimit`) и/или `profileId` из
   формы/API (явные поля поверх профиля, если заданы оба).
2. Для standalone-чата (`CreateChat`, `ChatWorkspace != ""`):
   `chat_defaults`, если `agent == native` и в нём задан выбор; иначе
   personal default.
3. Для проектной сессии: project default для корня проекта (worktree
   нормализуется к `Worktree.Repo`, как в `NativeMCPSettings`; для не-git
   папки — `filepath.Clean(dir)`), иначе personal default.
4. Встроенный fallback: текущее поведение `Factory.Start` — первая модель
   каталога (`models[0]`), глобальный лимит шагов.

Внутри одного уровня `model` и `effort` берутся вместе; `stepLimit` может
задаваться отдельно (0 = идти к следующему уровню/глобальной настройке).
Существующие сессии: `Session.Model`, `Session.Effort` и новый
`Session.StepLimit` закреплены в сессии; смена дефолтов применяется только к
новым сессиям (и к явному применению профиля). Существующие
`localStorage`-привычки (`gc.lastModel`, `gc.lastChatEffort`) не ломаем:
`NewSessionDialog` передаёт их как явный выбор, который имеет приоритет над
серверными дефолтами; при пустом выборе работают дефолты.

**Step limit в сессии и runtime.**

- Добавить `StepLimit int` (`json:"stepLimit,omitempty"`) в
  `domain.Session`/`SessionSnapshot`, `domain.Conversation`, `StartRequest`,
  `NativeRuntimeConfig`/`Conversation`; в SQLite — колонка `sessions.step_limit
  INTEGER NOT NULL DEFAULT 0 CHECK (...)`; старые сессии получают 0 (глобальный
  лимит).
- `NativeRuntime.runTurn`: если `conversation.StepLimit > 0`, использовать его,
  иначе `LoadTurnStepLimit(ctx)` (глобальная настройка). Автопродолжения
  `/goal` и субагенты получают тот же лимит из своей сессии/беседы.
- `NewForkSession` и создание дочерней Native-сессии копируют `StepLimit`
  родителя вместе с `Model`/`Effort`; явный профиль/дефолт может переопределить.
- `POST /api/sessions/{id}/model` расширяется опциональными `stepLimit` и
  `profileId` (старый body `{model, effort}` работает как раньше). Для Native
  применение профиля/изменение stepLimit сохраняет сессию и при необходимости
  делает то же, что `SetModel`: idle runtime перезапускается, running —
  помечается `restart` (Native `SetModel` уже возвращает `ErrRestartRequired`).
  Добавить отдельную проверку допустимого `stepLimit` и ошибку
  `domain.ErrInvalidModel`/`app.ErrNativeTurnStepLimit` → HTTP 400.
- Создание сессии (`POST /api/sessions`, `POST /api/chats`) принимает
  опциональные `profileId` и `stepLimit`.

**Fallback при удалённой модели.**

- При разрешении дефолта/профиля для **новой** сессии, если свежий (не stale,
  без ошибки) каталог Native доступен и выбранной модели в нём нет (или
  effort недоступен для модели), resolver переходит к следующему уровню
  приоритета: project default → personal default → первая модель каталога; для
  профиля — к следующему уровню после ошибки профиля. Если каталог недоступен
  или stale, выбор не переписывается: сохраняется текущее поведение
  `Factory.Start` (проверка при старте, когда провайдерский кэш ответит
  успешно).
- При явном применении профиля/выборе существующей сессии и удалённой модели —
  не подменять молча: вернуть `domain.ErrInvalidModel` с понятным сообщением
  (UI покажет «model no longer listed»). Уже закреплённая сессия при
  последующем удалении модели сохраняет текущее правило: ошибка в
  `Factory.Start`, пользователь выбирает другую модель.
- Effort, не входящий в `ModelInfo.Efforts` при доступном каталоге, считается
  невалидным для этого выбора; пустой effort допустим всегда.

**Применение профиля.**

- `POST /api/sessions/{id}/profile` (или через расширенный `/model` с
  `profileId`) для Native: проверить профиль и модель, записать
  `Model/Effort/StepLimit` в сессию; если runtime attached — перезапустить
  idle или отложить restart как при `SetModel`, чтобы новые параметры
  применились к следующему ходу. Для не-Native сессии — 400.
- Выбор профиля доступен в `ModelPicker` (секция «Profiles», preferred сверху)
  и в настройках профилей. В `NewSessionDialog` достаточно серверных
  дефолтов; при желании можно добавить выбор профиля в форму Native, но это не
  обязательно для минимального UX.

### 3. Write-only credentials UI и хранилище

**Хранилище.**

- OpenRouter managed key: новый файл `<data>/native/openrouter.key` (права
  0600, каталог 0700), plain key без JSON/dotenv-обёртки. Не хранить ключ в
  SQLite: он не попадёт в дампы/события/экспорт истории и останется рядом с
  уже существующим `native/codex.json`.
- Атомарная запись: temp-файл в том же каталоге, `Chmod(0600)`, запись, `Sync`,
  закрытие, `Rename`; ошибки без содержимого ключа. Запись/очистка
  сериализуются mutex/`flock` (по образцу `CodexAuth.locked`), чтение — с
  ограничением размера (1 MiB), запретом пробелов/`$`/управляющих символов;
  пустой ключ после `TrimSpace` не принимается. Ошибки — общие сообщения, как
  в `KeyFile`.
- `CodexAuth`: добавить `Logout(ctx)` (под тем же `.lock` удалить credential
  file, `os.ErrNotExist` считать успехом) и при необходимости `Status(ctx)` —
  чтение метаданных без сетевого refresh. Существующие `Credential`,
  `Begin`/`Complete`, refresh и `save` не меняются.
- Единый `OpenRouterKeyStore` в `internal/adapters/openai` (реализует
  `CredentialSource` и интерфейс для записи):
  - приоритет источников: managed file → `-native-openrouter-key-file`
    (`KeyFile`) → `OPENROUTER_API_KEY` (снимок окружения на старте, как
    сейчас);
  - `Save` пишет только managed; `Clear` удаляет только managed, после чего
    действует legacy-источник, если он есть (UI обязан это показать);
  - `Import` читает текущий legacy-источник (файл/OpenCode auth/env) и
    атомарно записывает его значение в managed, не возвращая секрет клиенту и
    не изменяя исходный файл/env;
  - статус `{configured, source: "managed"|"file"|"env"|"none", managed,
    canImport}` никогда не содержит ключ и его фрагмент.
- В `cmd/go-chamber/main.go` всегда регистрировать провайдер `openrouter` с
  этим store (а не только при наличии credentials на старте), чтобы ключ,
  добавленный через UI, сразу появлялся без перезапуска. `Codex` остаётся
  зарегистрированным всегда. После любого изменения credentials вызывать
  `nativeFactory.InvalidateModels()`; model picker при следующем открытии
  получит новый каталог. Ошибка отсутствия ключа у провайдера остаётся
  штатной ошибкой каталога/запроса (`"openrouter API key required"`), а не
  падением сервера.

**Миграция env/file → managed.**

- Явная, не автоматическая при старте: при первом запуске с legacy-источником
  статус показывает `source: "file"` или `"env"`, `canImport: true` и кнопку
  импорта. Это не копирует секрет на диск без действия владельца.
- После импорта `source: "managed"`, импорт идемпотентен (повторный — no-op или
  ошибка «already managed» без секрета); `Clear` удаляет managed, и статус
  снова показывает legacy, если env/файл задан. Чтобы полностью отключить
  OpenRouter, пользователь должен сам убрать env/файл; UI пишет это в подсказке.
- Существующие CLI-флаги и env продолжают работать без миграции — обратная
  совместимость полная.

**Codex OAuth.**

- Flow остаётся текущим: UI вызывает существующий
  `POST /api/agents/native/login`, показывает `userCode`/`url` и опрашивает
  статус (`GET /api/account?agent=native` и/или новый credentials status);
  `OnLogin` сбрасывает кэш моделей.
- Добавляется только disconnect: `DELETE` credential-файла под lock. Перед
  удалением отменить активный фоновый `StartLogin` (как уже делает повторный
  `StartLogin`); если refresh/login уже в критической секции, lock
  сериализует операции, final state — файл удалён. Активные HTTP-запросы с уже
  полученным access token не обрываются; следующий запрос получит
  `ErrNotLoggedIn` и UI предложит подключиться снова. Замена = повторный
  `Connect`/`Reconnect`: новый успешный `Complete` атомарно заменяет файл,
  неудачная попытка оставляет старый credential.
- После logout/replace также `InvalidateModels()`. Если аккаунт/ключ
  сменились, старые `Replay` в Native-истории имеют другой `Source`; чтобы
  существующий чат не умирал с ошибкой replay, в `NativeRuntime.stream` при
  ошибке до сетевого запроса (sentinel `app.ErrModelReplayStale` из
  `request.go`) один раз очистить `Replay` у сообщений и повторить запрос (без
  emit/usage это безопасно); прямой вызов `Client` по-прежнему отклоняет
  чужой replay (существующий protocol test сохраняется). Активные разговоры
  не нужно перезапускать вручную.

**API (write-only).**

Все маршруты — под существующей auth-защитой; ответы `Cache-Control:
no-store`; ключ передаётся только в JSON body, не в query/URL; обработчики не
логируют body.

- `GET /api/settings/native/credentials` →
  `{openrouter:{configured,source,managed,canImport}, codex:{configured,source}}`.
- `PUT /api/settings/native/credentials/openrouter` `{ "key": "..." }` →
  проверка, атомарная запись managed, `InvalidateModels`, ответ — статус без
  ключа. Ошибка валидации — 400 с текстом без значения ключа.
- `DELETE /api/settings/native/credentials/openrouter` → удалить managed,
  `InvalidateModels`, вернуть статус (идемпотентно).
- `POST /api/settings/native/credentials/openrouter/import` → скопировать
  legacy в managed, вернуть статус; если импортировать нечего — 409/400 с
  безопасным текстом.
- `DELETE /api/settings/native/credentials/codex` → отключить Codex (под
  lock), `InvalidateModels`, вернуть статус/204 (идемпотентно).
- Существующие `GET /api/account?agent=native` и
  `POST /api/agents/native/login` сохраняют контракт; `NativeAccounts`
  расширяется методами статуса/записи/очистки (через `app.NativeCredentials`
  сервис или общий порт), чтобы HTTP-адаптер не знал формат файлов.

**UI.**

- В `AccountPanel.tsx` для Native: блок credentials с двумя строками:
  - **OpenRouter API key**: статус (Managed / Key file / Environment / Not
    configured), при legacy — кнопка **Import to go-chamber storage**; поле
    `type="password"`, `autocomplete="new-password"`, `spellCheck=false`, без
    prefill и без чтения сохранённого значения; кнопки Save/Replace и Clear
    (Clear с подтверждением, если managed задан); после сохранения state
    поля очищается; при Clear показывается предупреждение, если остался
    legacy-источник.
  - **Codex subscription**: текущий device-code login; при подключённом
    аккаунте — **Disconnect** с подтверждением; повторный Connect заменяет
    credential.
- Настройки `Settings → Agents & models`: добавить секцию **Native model
  profiles** (список, редактор: name, model picker с поиском, effort из
  каталога, max steps per turn 0 = global, Preferred; save/delete/validation) и
  **Native defaults** (Personal default; Project default для активного
  проекта/сессии, путь проекта показывается как в `NativeMCPSettings`; выбор
  «из профиля» или вручную; Clear). В существующем `ChatDefaultsSettings` для
  Native показать поле step limit (общий chat scope) и не показывать его для
  других агентов.
- В `ModelPicker` — секция «Profiles» (preferred первыми), выбор применяет
  профиль к сессии; при ошибке удалённой модели показывается ошибка и
  текущий выбор остаётся.
- `settingsCatalog.ts`/`SettingsDialog.test.tsx`: новые `data-setting` id и
  поиск.

## Изменения по слоям, API/маршруты, миграции БД, UI

### Domain / app

- `internal/domain/session.go`: `Session.StepLimit` + `Snapshot`/`Restore`/
  `NewForkSession`; валидатор step limit.
- `internal/domain/model.go`: `Conversation.StepLimit`.
- `internal/app/ports.go`: `StartRequest.StepLimit`; при необходимости
  `ErrModelReplayStale` (или в `app`); интерфейсы/типы статусов credentials и
  профилей (`NativeModelProfile`, `NativeModelChoice`, `NativeCredentialState`).
- Новый `internal/app/native_model_settings.go` (по образцу
  `native_runtime_settings.go`): репозиторий/сервис профилей и
  personal/project дефолтов, валидация, resolve с fallback, project root
  callback (как `NativeMCPSettings`).
- Новый `internal/app/native_credentials.go`: use case статуса/сохранения/
  очистки/импорта/логаута; ключ не возвращается наружу; вызывает callback
  инвалидации каталога.
- `internal/app/chat_defaults.go`: добавить `StepLimit` в `ChatDefaults` и
  валидацию; сохранить старые JSON-поля.
- `internal/app/native_runtime_settings.go`: `RetryMaxAttempts` (1–5, default
  3), `SetRetryMaxAttempts`.
- `internal/app/manager.go`, `chat_folders.go`, `native_child.go`,
  `native_runtime.go`, `native_goal.go`: применение дефолтов при создании,
  прокидывание `StepLimit` в `StartRequest`/`Conversation`, лимит шагов из
  сессии, apply profile/restart, безопасное восстановление stale replay.
- `internal/app/native_turn_model.go`: валидация/разрешение с учётом
  stepLimit при необходимости; существующая модель/effort логика сохраняется.

### Adapters

- `internal/adapters/openai/client.go`: retry-loop в `Stream`, `httptrace`,
  `Retry-After`, backoff/jitter, `waitContext`, callback `MaxAttempts`,
  тестовый hook задержки; `HTTPError` без тела; структура ошибок сохранена.
- `internal/adapters/openai/request.go`: sentinel ошибки replay mismatch
  (обёртка существующего текста).
- `internal/adapters/openai/keyfile.go`/новый `openrouter_store.go`: managed
  key store, атомарная запись/очистка/импорт/статус, приоритет источников.
- `internal/adapters/openai/codex_auth.go`: `Logout`, `Status` (read-only),
  переиспользование `locked`/`save`.
- `internal/adapters/openai/accounts.go`: интеграция store/status/change
  callback; `Account`/`StartLogin` контракт сохраняется.
- `internal/adapters/native/factory.go`: всегда открытый `openrouter` provider
  с dynamic store, `InvalidateModels` на изменения, `StepLimit` в
  `Conversation`, учёт `MaxAttempts`/каталог без retry, fallback на уровне
  app/Factory по согласованным правилам.
- `internal/adapters/sqlite`:
  - миграции (следующие после 0052):
    - `0053_native_model_profiles.sql` — таблица профилей;
    - `0054_native_model_defaults.sql` — таблица personal/project дефолтов
      (`project TEXT PRIMARY KEY`, пустой ключ = personal, model/effort/
      step_limit с CHECK);
    - `0055_chat_defaults_step_limit.sql` — `ALTER TABLE chat_defaults ADD
      COLUMN step_limit ... DEFAULT 0 CHECK ...`;
    - `0056_native_runtime_retry.sql` — `ALTER TABLE native_runtime_settings
      ADD COLUMN retry_max_attempts ... DEFAULT 3 CHECK (1..5)`;
    - `0057_session_step_limit.sql` — `ALTER TABLE sessions ADD COLUMN
      step_limit ... DEFAULT 0 CHECK ...`.
  - репозитории: `native_model_profiles`, `native_model_defaults`,
    расширение `chat_defaults`, `native_runtime_settings`, `sessions`
    (`sessionCols`, Save/Load).
- `internal/adapters/http`:
  - `native_runtime_settings.go`: `retryMaxAttempts` (pointer в PUT).
  - новый `native_model_settings.go`: `GET /api/settings/native/models?session=…`,
    `PUT/DELETE /api/settings/native/profiles/{id}`,
    `PUT /api/settings/native/defaults/{scope}?session=…`,
    `POST /api/sessions/{id}/profile`.
  - новый `native_credentials.go`: маршруты `/api/settings/native/credentials…`.
  - `sessions.go`/`chat_defaults.go`: расширение DTO `profileId`, `stepLimit`;
    проброс в `Manager`.
  - `server.go`/`cmd/go-chamber/main.go`: wiring сервисов, callback
    `InvalidateModels`, всегда открытый OpenRouter store, перенос создания
    `nativeRuntimeSettings` до настройки клиентов при необходимости.
- `web/src/lib/api.ts`: типы/функции для профилей, дефолтов, credentials,
  stepLimit/retry; `AccountPanel.tsx`, `NativeRuntimeSettings.tsx`,
  `ChatDefaultsSettings.tsx`, `NewSessionDialog.tsx`, `ModelPicker.tsx`,
  `SettingsPages.tsx`, `settingsCatalog.ts` (см. UI выше).
- `docs/native-runtime.md`: обновить разделы credentials, retry, профили/
  дефолты, step limit; убрать «UI подключения ещё не реализован» и «не
  реализованы автоматические retries» после реализации.

## Этапы реализации и критерии готовности

### Этап 1. Retry-политика

- `openai.Client.Stream`: bounded retry, httptrace-проверка отправки,
  `Retry-After`, backoff+jitter, отмена, callback `retryMaxAttempts`; настройка
  в `native_runtime_settings` и HTTP/UI.
- Критерий готовности: unit/fake HTTP+SSE тесты на все классы ошибок,
  `Retry-After`, лимит попыток, отмену, consumer error, отсутствие повторов
  после 200/начала SSE и отсутствие секретов/тел в ошибках; существующие
  protocol/usage контракты зелёные; usage/Requests не удваиваются; race-тест
  параллельных Stream.

### Этап 2. Профили, дефолты и step limit

- Миграции 0053–0055, 0057; репозитории и `NativeModelSettings`; резолвер
  приоритетов и fallback; `StepLimit` в domain/start/runtime; apply profile;
  HTTP API; UI настроек и ModelPicker.
- Критерий готовности: сохранение/загрузка профилей и дефолтов переживает
  рестарт; приоритеты personal/project/chat проверены тестами; новая сессия
  получает нужные model/effort/stepLimit; при свежем каталоге удалённая модель
  даёт fallback, при stale/ошибке выбор сохраняется; закреплённая сессия не
  переключается молча; step limit применяется со следующего хода/после
  перезапуска; старые API/данные совместимы.

### Этап 3. Credentials managed store и UI

- `OpenRouterKeyStore` (managed file, import/clear/status), всегда открытый
  OpenRouter provider, `InvalidateModels`, `CodexAuth.Logout`,
  `NativeCredentials` сервис/маршруты, `AccountPanel` write-only UI;
  обработка stale replay после смены credential.
- Критерий готовности: ключ пишется атомарно с правами 0600, заменяется и
  очищается; импорт из env/файла/OpenCode auth выполняется без раскрытия
  секрета и не меняет источник; статус показывает корректный source/managed/
  canImport; после сохранения ключа каталог OpenRouter появляется без
  перезапуска; Codex logout/relogin не ломает refresh lock; в ответах/логах/
  ошибках нет секрета; существующий device OAuth flow и CLI-флаги/env
  работают как раньше.

### Этап 4. Интеграция, документация, e2e

- Обновить `docs/native-runtime.md`; добавить Playwright-сценарии и
  Vitest-тесты; прогнать целевые Go/Vitest/Playwright, затем `make check` для
  важной пачки перед релизом.
- Критерий готовности: новый e2e настроек и credentials проходит, полный
  набор не деградирует, покрытие `web/src/stores`, `web/src/lib` и карточек
  запросов ≥ 80%, ручной smoke с реальным OpenRouter/Codex (по возможности)
  фиксирует отсутствие утечек секрета.

## TDD-план

### Go unit / contract

- `internal/adapters/openai`:
  - fake HTTP/SSE provider: 429 с `Retry-After` (секунды и HTTP-date),
    проверка записанной задержки и отмены во время сна; 503 с exponential +
    jitter в допустимом диапазоне; 408/500/502/504/529 retry; 401/400/403/404
    и 200 с неверным Content-Type — одна попытка; исчерпание `MaxAttempts`;
    `Retry-After` больше потолка — без ожидания; dial error до `WroteRequest`
    — retry, ошибка после `WroteRequest` — нет; обрыв SSE после частичного
    текста/usage — без retry и без повторного `emit`; ошибка consumer — без
    retry; `Stream` возвращает usage ровно один раз; тело ответа с секретом не
    попадает в error.
  - обновить `TestNoAutomaticRetriesAndNoErrorBodySecrets`: 401 по-прежнему 1
    вызов, 429/503 теперь ограниченно повторяются; отдельный test на лимит.
  - race-тест: параллельные Stream/отмена/refresh credential не гоняются;
    случайные jitter-задержки не тестировать на точное время.
  - `OpenRouterKeyStore`: приоритет managed > file > env, atomic save (0600,
    temp+rename), clear fallback, import из plain/dotenv/OpenCode auth,
    валидация без эха ключа, corrupted/oversized file, конкурентные save/read.
  - `CodexAuth`: logout под lock во время refresh, idempotent logout, status
    без сетевого refresh, повторный login заменяет файл, старые тесты refresh
    race/0600/redirect без изменений.
  - replay sentinel: прямой Client всё ещё отклоняет чужой replay; runtime
    очищает и повторяет один раз после смены credential без сетевого запроса
    на первой попытке.
- `internal/adapters/native`: всегда зарегистрированный openrouter без ключа;
  после `InvalidateModels` каталог появляется/исчезает; StepLimit из
  `Conversation`; удалённая модель в свежем каталоге и stale-поведение;
  публикация `Models` не содержит секретов.
- `internal/app`:
  - `NativeModelSettings`: валидация id/name/model/effort/stepLimit; CRUD
    профилей; приоритет personal/project/chat; resolve для новой сессии и
    fallback по свежему каталогу; stale/ошибка каталога сохраняет выбор;
    применение профиля (restart deferred/idle); удаление профиля не ломает
    сессии/дефолты; step limit в fork/child.
  - `NativeCredentials`: статус, save/clear/import/logout делегирование,
    invalidate callback, ключ не в возвращаемых структурах/ошибках.
  - `NativeRuntimeSettings`: retry max attempts default/валидация;
    `Stream`/usage accounting один раз на логический запрос.
  - `Manager`: CreateSession/CreateChat с дефолтами; SetModel/profile
    сохраняют совместимость; start request содержит stepLimit; очередь/
    scheduled model validation не ломается.
- `internal/adapters/sqlite`: миграции с нуля и поверх существующей БД;
  persistence профилей/дефолтов/step_limit/retry; старые строки получают 0/3;
  идемпотентность повторного открытия; миграционный тест `migrations_test`.
- `internal/adapters/http`: новые маршруты (GET/PUT/DELETE, auth, 400/404/409),
  write-only: в JSON-ответах, ошибках и заголовках нет ключа; `Cache-Control:
  no-store`; старый body `PUT /api/settings/native` с одним
  `turnStepLimit` не сбрасывает retryMaxAttempts; расширенные session DTO
  обратно совместимы.

### Frontend Vitest

- `NativeRuntimeSettings.test.tsx`: новое поле max attempts, сохранение/
  ошибка/валидация 1–5, старое поведение turn limit.
- `ChatDefaultsSettings.test.tsx`: step limit виден только Native, сохраняется
  в `profile`/API.
- новые тесты `NativeModelSettings.test.tsx`: список/редактор/удаление
  профилей, preferred, personal/project default, выбор модели/effort,
  состояния loading/error/empty.
- `AccountPanel.test.tsx`: Native OpenRouter статус по source, поле пароля
  пустое и очищается после сохранения, ключ не рендерится повторно, import и
  clear с подтверждением, предупреждение про оставшийся env/file, Codex
  disconnect с подтверждением; старые тесты Claude/Codex/OpenCode не ломаются.
- `ModelPicker.test.tsx`: секция профилей, preferred первым, применение
  профиля, ошибка удалённой модели, существующие тесты search/effort/refresh.

### Playwright e2e

- `native-model-profiles.spec.ts`: создать профиль и project/personal default
  в Settings, перезагрузить страницу — значения сохранились; создать новую
  Native-сессию (с fake provider) и проверить выбранные модель/effort/step
  limit в сессии/ходе; применить профиль к открытой сессии.
- `native-credentials.spec.ts`: задать OpenRouter key через Native Account
  panel (тестовый ключ), увидеть masked/configured статус и source managed,
  перезагрузить — статус сохранился, значение поля не восстановлено, в DOM/
  network response нет ключа; заменить, импортировать legacy (если настроен
  тестовый провайдер), очистить; проверить, что каталог OpenRouter обновился.
- `native-retry.spec.ts` (или интеграционный Go-тест в `cmd/go-chamber/native_test.go`):
  fake HTTP provider отвечает 429 с `Retry-After: 0`, затем SSE-ответом;
  пользователь получает один ответ, нет дублей текста, usage учтён один раз;
  второй сценарий — обрыв SSE → ошибка без retry.
- Обновить existing `native-runtime-settings.spec.ts` под новое поле.

## Риски, edge cases и обратная совместимость

### Риски

- **Секреты в логах/ошибках/экспорте.** Митигация: хранить managed key только
  в файле 0600, не в SQLite/событиях; статусные DTO без ключа и суффиксов;
  ошибки без тела ответа/ключа; не логировать body; `Cache-Control: no-store`;
  тесты явно ищут секрет в JSON/ошибках; не использовать URL/query.
- **Двойное списание и двойной usage.** Retry только до чтения тела/начала
  SSE; транспортный retry только до `WroteRequest`; usage/Requests считаются
  один раз на логический `Stream`; ошибки SSE после частичного usage не
  повторяются. Остаточный риск — провайдер может списать за 429/5xx или
  потерянный ответ; это ограничено малым числом попыток и отсутствием
  локальных side effects.
- **Гонки refresh/logout/замены credential.** `CodexAuth.locked` (`flock`)
  уже сериализует refresh/save; logout/status должны использовать тот же lock;
  повторный login отменяет старый polling; managed key пишется атомарным
  rename; `InvalidateModels` не мутирует map провайдеров (OpenRouter
  регистрируется сразу), поэтому нет гонки добавления в map.
- **Блокировка UI/зависший turn.** Backoff ограничен 30 s, `Retry-After`
  уважается, но ограничен потолком, отмена `Interrupt`/закрытие сессии прерывает
  ожидание; settings/status запросы не делают сетевых refresh-ов; каталог
  имеет собственный 30s timeout.
- **Утечка/потеря пользовательских credentials.** Не удаляем env и внешние
  файлы; явный импорт; clear только managed; предупреждение при остающемся
  legacy; неудачный повторный login не затирает старый файл; повреждённый
  файл не перезаписывается молча.
- **Stale replay после смены ключа/аккаунта.** Без обработки существующий чат
  падает с ошибкой replay; план добавляет одноразовую очистку replay в runtime
  по sentinel-ошибке до сети. Прямой Client сохраняет строгую проверку.

### Edge cases

- 429/503 с очень большим или некорректным `Retry-After`; 408/500 без
  заголовка; 200 с `text/html`; SSE оборвался после текста/до финального
  события; SSE с tool-call до обрыва (не исполнять, не retry);
  `Retry-After: 0`; отмена ровно во время backoff; `MaxAttempts=1`.
- Ключ с пробелом/переводом строки/`$`; пустой ключ; очень длинный ключ;
  managed-файл отсутствует/повреждён/нечитаем; env задан, но managed пуст;
  импорт при одновременно существующих file и env (приоритет file, как в
  текущем main); одновременные save/clear/запрос inference.
- Codex: logout без входа; logout во время refresh или device polling;
  повторный connect с другим аккаунтом; истёкший refresh token; удалённый
  `codex.json` при активной сессии; смена аккаунта и replay.
- Профили: пустой effort при непустой модели; effort не из каталога; модель
  удалена при свежем/stale каталоге; каталог недоступен; удаление профиля,
  на который ссылались только по скопированным значениям; применение профиля
  к running-сессии; fork/child/subagent с step limit; проект = worktree или
  не-git папка; chat workspace vs project; старые сессии со step_limit=0;
  старые строки `chat_defaults` без step_limit.
- Совместимость API: старый `PUT /api/settings/native` без
  `retryMaxAttempts`; старый `POST /api/sessions`/`/model` без `profileId`/
  `stepLimit`; `GET /api/account` для Native без новых полей; JSON-поля
  `omitempty`; существующие `localStorage`-выборы продолжают перекрывать
  серверные дефолты.

### Обратная совместимость

- Все существующие CLI-флаги (`-native-openrouter-key-file`,
  `-native-openrouter-url`, `-native-codex-auth`, `-native-codex-url`,
  `-native-goal-auditor`) и env `OPENROUTER_API_KEY` продолжают работать;
  env/file — fallback, managed key имеет приоритет только после явного
  сохранения/импорта.
- Существующие сессии, их `Model`/`Effort`, история и `ModelReplay` читаются
  без миграции данных; новые колонки имеют безопасные default (`step_limit 0`,
  `retry_max_attempts 3`). Старые API/UI-контракты сохраняются, новые поля
  опциональны.
- Существующие провайдеры/протоколы не добавляются; каталог/пикер продолжают
  работать с теми же `provider:model` ID. При отсутствии ключа OpenRouter
  ошибка каталога/запроса остаётся явной, но не ломает запуск сервера.

## Открытые вопросы и зависимости

1. Нужна ли автоматическая миграция env/file → managed при первом старте
   (вместо явной кнопки Import)? План выбирает явную миграцию ради
   предсказуемости и безопасности; подтвердить.
2. Достаточно ли глобальной настройки `retryMaxAttempts` (1–5) без настройки
   базовой задержки/потолка из UI? Константы 500 ms/8 s/30 s можно вынести в
   настройки позже.
3. Отключение Codex — только удаление локального файла (без server-side
   revoke)? Существующий OAuth-поток не имеет revoke endpoint; для локального
   single-user приложения это ожидаемо, но стоит подтвердить.
4. Должен ли `project default` работать для не-git папок по `Clean(dir)` (как
   MCP) или только для git-проектов? План повторяет поведение
   `NativeMCPSettings`.
5. Нужен ли отдельный UI-выбор профиля в `NewSessionDialog`, кроме серверных
   дефолтов и секции Profiles в `ModelPicker`? В плане минимум — дефолты +
   ModelPicker.
6. Нужно ли показывать/редактировать `stepLimit` отдельно у сессии, если он
   задан не профилем, а дефолтом? План хранит его в сессии и даёт менять через
   профиль/дефолт и опциональное поле API.

Зависимости: внешних от PLAN1–PLAN8 нет; схема миграций продолжает
существующую нумерацию после 0052; для `NativeModelSettings` переиспользуется
`git.Repo.ProjectRoot` и паттерн personal/project из `NativeMCPSettings`;
изменения не конфликтуют с PLAN7 (экспорт истории не содержит секретов, так
как ключ не хранится в событиях) и PLAN3 (таймауты/повторы инструментов не
затрагиваются).

Оценка сложности: **M/L**, примерно **6–8 инженерных дней** (retry ~1–1.5,
профили/дефолты/step limit ~2–3, credentials/UI ~1.5–2, тесты/e2e/доки ~1–1.5).
Основная сложность — аккуратно провести step limit через domain/SQLite/start
request и не сломать существующие сессии/каталоги, а также удержать
write-only и retry-инварианты тестами.

---

### Резюме

- Текущий Native читает OpenRouter key только из env/файла на старте, Codex OAuth хранит свой `codex.json`, а `native/openrouter.key` и write-only UI отсутствуют.
- Retry добавляется в `openai.Client.Stream`: только до чтения SSE (408/429/5xx и dial-ошибки до отправки запроса), backoff+jitter, `Retry-After`, отмена и однократный учёт usage.
- Вводятся `NativeModelProfile {model, effort, stepLimit, preferred}` в SQLite, personal/project дефолты, chat scope через `chat_defaults`, приоритеты и fallback для удалённой модели новых сессий.
- `StepLimit` проходит через сессию/беседу/start request и применяется со следующего хода или после перезапуска; глобальный лимит остаётся fallback.
- OpenRouter key — managed-файл 0600 с атомарной записью, приоритетом managed→file→env, явным импортом legacy и статусом без секрета; Codex OAuth сохраняет flow и получает disconnect/status.
- Смена credentials инвалидирует кэш моделей; OpenRouter всегда зарегистрирован, stale replay безопасно сбрасывается в runtime.
- API/UI расширяются аддитивно (settings, profiles, credentials, ModelPicker), TDD покрывает fake HTTP/SSE retry, SQLite-миграции, write-only HTTP, Vitest и Playwright e2e.
- Оценка: M/L (~6–8 дней), внешних зависимостей нет; открытые вопросы — авто/явная миграция ключа, лимит `Retry-After`, локальный logout без revoke и не-git project default.
