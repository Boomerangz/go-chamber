# PLAN4 — LSP-навигация по коду

> **Синхронизация с `main` (2026-12-18, коммит `409744b8`):**
> - Зависимости из Волны 1 (`PLAN1`–`PLAN3`) уже реализованы в `main`: существуют `app.ToolRegistry`, `app.ToolProvider`, `app.ToolBinding`, `Tool.Timeout`, `app.HookRunner` и `Factory.RegisterProviders` (`internal/adapters/native/providers.go`).
> - В `internal/app/tool_registry.go` уже 14 стандартных групп (`standardToolGroups`); при реализации добавляем 15-ю группу `"lsp"`.
> - **Актуальный номер SQLite-миграции:** последняя миграция в `main` — `0063_session_step_limit.sql`, `PLAN5` резервирует `0064_team_tasks.sql`. Все упоминания `0057_native_lsp.sql` ниже читать как **`0065_native_lsp.sql`** (или следующий свободный номер при фактическом мерже).
> - Раздел «Текущее состояние по коду» ниже сохранён как исходный контекст; перед стартом сверять детали `nativetools`/`native_runtime` с текущим `main`.

Связь с [PLAN.md](PLAN.md): пункт 4 макроплана («LSP-навигация по коду», приоритет P1, Волна 2).
План опирается на [PLAN1.md](PLAN1.md): реестр инструментов, `ToolProvider`/`ToolBinding`,
tool sets и группы, settings/HTTP/UI-паттерны. Согласуется с
[PLAN2.md](PLAN2.md) и [PLAN3.md](PLAN3.md) в части контракта инструментов и таймаутов
(`Tool.Timeout`), но не требует их функциональности. Реализуется под текущую архитектуру
`domain → app → adapters`, один Go-бинарник, встроенный frontend, TDD и e2e.

## Цель и границы

Цель — дать Native-агенту семантическую навигацию по коду через локальные
stdio language servers, настраиваемые владельцем, без Node-инфраструктуры в рантайме
и без новых зависимостей:

- один read-only модельный инструмент `lsp` с четырьмя операциями:
  `goToDefinition`, `findReferences`, `goToImplementation`, `hover`;
- Go-порт LSP (`app.LspService`) и адаптер `internal/adapters/lsp`:
  stdio-транспорт (LSP base protocol `Content-Length` + JSON-RPC 2.0), жизненный цикл
  `initialize`/`initialized`/`shutdown`/`exit`, пул процессов на `(сервер, workspace)`,
  transient `didOpen` → запрос → `didClose`, таймауты и отмена;
- конфигурация серверов (команда, аргументы, расширения → `languageId`, env-ссылки,
  scope personal/project) с хранением в SQLite, HTTP API и формой в настройках;
- интеграция в Native tool set (группа `lsp`, встроенные наборы `default`, `read-only`,
  `coding`) и в существующие permission rules.

### Что явно не входит

- Browser/computer use, sandbox для LSP-процессов, workspace-write sandbox.
- Новые LLM-провайдеры Native, desktop, i18n, TTS/voice, IM, LiveShare, SSH,
  plugin marketplace.
- Изменение циклов Claude Code / Codex / OpenCode: у них собственные LSP/тулы;
  `lsp` доступен только Native.
- Автоустановка, скачивание или встроенный каталог language servers; сервер — только
  явно настроенная владельцем команда на хосте. Автодетект языка/менеджера пакетов нет.
- Symbols/call hierarchy/code actions/rename/diagnostics/formatting и любые операции,
  изменяющие код; generic JSON-RPC escape hatch для модели закрыт.
- Инкрементальная синхронизация документов (`didChange`), хранение открытых документов,
  file watcher и запись файлов по `workspace/applyEdit`.
- Кросс-процессный/глобальный пул серверов между сессиями: пул живёт в рамках одного
  Native runtime и закрывается вместе с ним.
- Поддержка Windows как платформы запуска процессов: go-chamber уже использует Unix-only
  `syscall.SysProcAttr{Setpgid}` и `unix.O_NONBLOCK` без build tags. URI/пути в протоколе
  проектируем переносимыми (см. риски), но Job Objects/Windows-запуск — вне рамок.

## Текущее состояние по коду

### Чего нет

- В репозитории нет ни одного упоминания LSP-клиента, language servers, модели или
  инструмента `lsp` (grep по `*.go`, `*.ts`, `*.tsx`, `docs/` без PLAN-файлов пуст).
- `internal/adapters/nativetools/tools.go` отдаёт только `read`, `write`, `edit`, `bash`,
  `ls`, `find`, `grep`; `NeedsApproval` захардкожен (без approval только
  `read`/`ls`/`find`/`grep`). `Tools.relative` допускает абсолютные пути только через
  `filepath.Rel(Cwd, ...)`, `Execute` открывает файлы через `os.OpenRoot` и проверяет
  UTF-8/4 MiB.
- `internal/app/native_runtime.go`: `NativeTools` — три метода (`Definitions`,
  `NeedsApproval`, `Execute`), `NativeRuntimeConfig` не знает про LSP; `execute`
  проверяет `known` по `definitions()`, permission rules, read-only/approval; таймаута
  инструмента (PLAN3) в текущем коде ещё нет.
- Нет настроек language servers, HTTP-маршрутов и UI.

### Что можно переиспользовать

- **PLAN1 tool registry/provider**: `ToolProvider`/`ToolBinding`, группы, `NeedsApproval`,
  `Prepare(ctx) ([]string, error)`, `Close()`, `Tool.Timeout` (PLAN3). `lsp` — обычный
  провайдер, ядро `domain`/`app` не расширяется протокольными типами.
- **`internal/adapters/mcpclient/dynamic.go`**: образец динамического провайдера —
  загрузка эффективных настроек на ход, сравнение конфигураций, закрытие старых
  соединений, возврат `changed`-имён, скрытие/появление инструментов в `Definitions`.
  Процессный паттерн `mcpclient.Connect` (`exec.Command` без shell, `cmd.Dir = cwd`,
  `env` как ссылки на переменные окружения хоста, таймаут старта 20 с, `Close`).
- **`internal/adapters/command/command.go`** и `nativetools.shell`: запуск процесса без
  shell в отдельной группе процессов (`Setpgid: true`), `Cancel` → `Kill(-pid)`,
  `WaitDelay`, ограниченный буфер вывода. Для LSP нужен тот же принцип убийства
  process group при teardown.
- **`internal/adapters/fsys/workspace_text.go`**: чтение файла относительно workspace
  через `os.OpenRoot` + `O_NONBLOCK`, проверка `IsLocal`, regular-файла, лимита и UTF-8.
  Для LSP-исходника нужен тот же containment (реализуем локально в адаптере, не
  завязывая адаптер на адаптер).
- **`internal/app/native_mcp.go` + `sqlite/native_mcp.go` + `http/native_mcp.go`**:
  scoped-настройки personal/project через `SessionRepo` + `projectRoot`, JSON-body в
  таблице `(project, name)`, env-ссылки вместо секретов (`mcpEnvName`), CRUD `GET/PUT/DELETE`,
  ошибка валидации `ErrNativeMCP` → 400, предупреждения `Prepare` в транскрипте.
- **`internal/app/native_runtime_settings.go` + `sqlite/native_runtime_settings.go` +
  `http/native_runtime_settings.go` + `NativeRuntimeSettings.tsx`**: образец singleton-настройки,
  HTTP и формы; для LSP используем более близкий MCP-паттерн (список серверов, scope).
- **`internal/app/native_permission_rules.go`**: `resources(...)` извлекает путь из
  аргументов `read`/`write`/`edit`/`ls`; туда же добавляем `lsp` (`file_path`).
- **`nativetools/discovery.go`**: стиль проверки схем/описаний и ограничение вывода
  (`maxOutput = 64 KiB`), `TestAdvertisedToolsHaveValidSchemasAndPermissionPolicy` как
  образец теста для новых модельных инструментов.
- **Справочник dsh** (`/Users/igorzygin/Develop/luna-agency/.upstream/deepseek-harness`,
  `packages/lsp/{lsp,lsp-stdio,tool-lsp}`, `docs/subsystems/lsp.md`): закрытый набор из
  четырёх операций, zero-based UTF-16 на границе LSP и one-based у модели, transient
  `didOpen`/`didClose`, нормализация `Location`/`LocationLink`/`Hover`, capability-проверки,
  отказ от не-UTF-16, обработка server→client запросов, bounded framing/teardown,
  форматы отрисовки и коды ошибок. Реализация — на Go stdlib, без переноса Node-фреймворка.

## Детальный дизайн

### 1. Seam/порт LSP (`internal/app/lsp.go`)

Прикладной слой владеет только нейтральными типами запроса/результата и одним портом;
протокольные типы (JSON-RPC, capabilities, wire-структуры) остаются в адаптере.

```go
type LspOperation string

const (
    LspGoToDefinition     LspOperation = "goToDefinition"
    LspFindReferences     LspOperation = "findReferences"
    LspGoToImplementation LspOperation = "goToImplementation"
    LspHover              LspOperation = "hover"
)

// Позиция LSP: ноль-основанная, character — UTF-16 code units.
type LspPosition struct{ Line, Character int }

type LspRange struct{ Start, End LspPosition }

type LspLocation struct {
    URI   string // verbatim из сервера, file: или иной
    Range LspRange
}

type LspHover struct {
    Contents string
    Range    *LspRange
}

type LspQuery struct {
    Operation     LspOperation
    FilePath      string // относительно workspace или абсолютный внутри него
    Position      LspPosition
    WorkspaceRoot string // канонический корень сессии
}

type LspResultKind string

const (
    LspResultLocations LspResultKind = "locations"
    LspResultHover     LspResultKind = "hover"
)

type LspResult struct {
    Kind         LspResultKind
    Locations    []LspLocation // для Kind == locations
    Hover        *LspHover     // nil = нет hover-информации
    WorkspaceURI string        // канонический file: URI корня для relativization
}

type LspService interface {
    Query(ctx context.Context, query LspQuery) (LspResult, error)
}

// LspError несёт стабильный код; текст для модели/логов — Error().
type LspError struct {
    Code    string
    Message string
}

func (e *LspError) Error() string { return "[" + e.Code + "] " + e.Message }
```

Коды ошибок (стабильные строки, по мотивам dsh, но только нужные):

| Код | Когда |
|---|---|
| `LSP_INVALID_ARGS` | неверные аргументы инструмента (операция, координаты, путь) |
| `LSP_WORKSPACE_REQUIRED` | у вызова нет `WorkspaceRoot` (в Native cwd всегда есть) |
| `LSP_FILE_OUTSIDE_WORKSPACE` | исходник вне workspace/симлинк наружу |
| `LSP_UNAVAILABLE` | нет включённого сервера для расширения или LSP не настроен |
| `LSP_UNSUPPORTED_OPERATION` | сервер не заявил операцию или transient open/close |
| `LSP_UNSUPPORTED_ENCODING` | сервер выбрал `positionEncoding` ≠ `utf-16` |
| `LSP_SPAWN_FAILED` | процесс не запустился (нет файла, EACCES, env-переменная не задана) |
| `LSP_SERVER_EXITED` | сервер завершился/закрыл stdin (с bounded stderr tail) |
| `LSP_PROTOCOL_ERROR` | сломан framing или JSON от сервера |
| `LSP_MESSAGE_TOO_LARGE` | сообщение превысило лимит |
| `LSP_MALFORMED_RESPONSE` | `initialize` или результат операции не по протоколу |
| `LSP_SERVER_ERROR` | JSON-RPC error-ответ сервера (код и текст сохраняются) |
| `LSP_TIMEOUT` | истёк внутренний дедлайн (initialize/запроса) без внешней отмены |

Ошибки оборачиваются `%w`; адаптер инструмента возвращает их как `error`, рантайм
показывает `Tool error: ...` с кодом. Отдельных новых сущностей в `domain` нет:
LSP-запрос/результат — прикладная возможность, как `Skill` в PLAN2, не доменный инвариант.

### 2. stdio-транспорт: framing и JSON-RPC

Пакет `internal/adapters/lsp` (без внешних зависимостей, только stdlib).

**Framing (`framing.go`)** — LSP base protocol поверх `stdin`/`stdout` дочернего процесса:

- запись: `Content-Length: <len>\r\n\r\n` + UTF-8 JSON без лишнего перевода строки;
  сериализуем `json.Marshal`/`Encoder` без HTML-escape-различий, длина — в байтах тела;
- чтение: `bufio.Reader` читает заголовок до пустой строки (`\r\n\r\n`), но не доверяет
  размеру: лимит заголовка 64 KiB, если разделитель не встретился — `LSP_PROTOCOL_ERROR`;
  заголовки регистронезависимы (`Content-Length`, `content-length`), прочие
  (`Content-Type`) игнорируются; отсутствующий/нечисловой/отрицательный `Content-Length` —
  ошибка; тело больше лимита (16 MiB) — `LSP_MESSAGE_TOO_LARGE` **до** выделения буфера;
  тело декодируется строго в `json.RawMessage`/`json.RawMessage`, битый JSON — фатальная
  `LSP_PROTOCOL_ERROR` (позиция в потоке потеряна, соединение убивается);
- несколько сообщений в одном чанке и сообщение, разбитое на произвольные куски, —
  штатный случай; после фатальной ошибки дальнейшее чтение прекращается.

**JSON-RPC (`connection.go`)**:

- исходящие id — монотонный `int64` с 1, никогда не переиспользуются; `pending` под
  мьютексом: `id → chan response` (буфер 1); запись в stdin сериализуется отдельным
  мьютексом (одно сообщение = один `Write`), ошибка записи в stdin (сервер закрыл fd 0,
  но жив) — фатальная для соединения, все pending сразу отклоняются, чтобы не висеть до
  таймаута;
- ответ: `id` (number) + `result`/`error`; JSON-RPC error → `LspError{LSP_SERVER_ERROR}` с
  числовым кодом и сообщением; неизвестный id игнорируется;
- входящие server→client запросы (`id` number или string, сохраняем `json.RawMessage`
  для id): читающая горутина отвечает через writer, не блокируя разбор:
  - `workspace/configuration` → массив `null` длиной `len(items)` (статическая
    конфигурация сервера в v1 пустая);
  - `window/workDoneProgress/create`, `client/registerCapability`,
    `client/unregisterCapability` → `result: null`;
  - `workspace/applyEdit`, `workspace/executeCommand` и любые прочие → JSON-RPC error
    `-32601` (мы никогда не применяем правки и не запускаем команды для сервера);
  - server→client уведомления (`textDocument/publishDiagnostics`, `$/progress`, логи)
    игнорируются;
- `$/cancelRequest` — уведомление с `{id}` для отменяемого запроса; `exit` — уведомление
  без параметров (или `null`);
- stderr читается отдельной горутиной в bounded ring-tail (64 KiB) и постоянно
  вычитывается, чтобы процесс не вставал на полной трубе; tail попадает в текст ошибки
  завершения сервера, но не пишется в SQLite/логи целиком.

**Таймауты/отмена на соединении**:

- таймаут ожидания ответа на запрос (внутри общего дедлайна запроса): при срабатывании
  `ctx` или дедлайна отправляем `$/cancelRequest`, ждём ответа ограниченный grace
  (2 с); если ответ не пришёл — считаем инстанс испорченным, убиваем process group,
  отклоняем все pending (`LSP_TIMEOUT`/`ctx.Err()`), удаляем из пула;
- внешняя отмена (`ctx.Err()` хода/инструмента) не маскируется под `LSP_TIMEOUT`:
  возвращаем ошибку контекста, но процесс всё равно переиспользуем только если
  `$/cancelRequest` завершился штатно; иначе пересоздаём;
- зависшая запись в stdin не должна вешать закрытие: teardown закрывает пайпы и убивает
  группу процессов, блокирующийся `Write` разблокируется.

### 3. Жизненный цикл инстанса (`instance.go`)

Один инстанс = один процесс сервера для пары `(id конфигурации + отпечаток полей
команды/args/env, канонический workspace root)`.

**Запуск и initialize (лениво, на первом запросе к этому корню):**

1. Проверить/прочитать исходник (см. ниже) до спавна: невалидный путь/файл не должен
   оставлять живой процесс.
2. `exec.Command(command, args...)` без shell, `cmd.Dir = canonicalWorkspace`,
   `cmd.Env`: если в конфиге заданы `env`-ссылки, строим окружение как MCP
   (`os.Environ()` + `CHILD=os.LookupEnv(SOURCE)`, незаданная переменная → понятная
   `LSP_SPAWN_FAILED`, без утечки значений в ошибку); `Setpgid: true`, stdin/stdout pipes,
   stderr — bounded tail.
3. `initialize` (таймаут 20 с, плюс общий дедлайн запроса):
   - `processId`: `os.Getpid()` (go-chamber локальный однопользовательский; это позволяет
     серверу самому завершиться, если хост-процесс был убит жёстко; см. открытые вопросы),
   - `clientInfo: {name: "go-chamber", version: ...}`,
   - `rootUri` = канонический `file://` URI workspace, `workspaceFolders: [{uri, name: "workspace"}]`,
   - `capabilities`: `general.positionEncodings: ["utf-16"]`,
     `workspace.workspaceFolders: true`, `workspace.configuration: true`,
     `textDocument.synchronization.dynamicRegistration: false`,
     `textDocument.hover.contentFormat: ["markdown", "plaintext"]`,
     `textDocument.definition.linkSupport: true`,
     `textDocument.implementation.linkSupport: true`,
     `textDocument.references: {}`,
   - `initializationOptions: null` (в v1 не настраивается);
     проверяем, что `result` — объект и `capabilities` — объект, иначе
     `LSP_MALFORMED_RESPONSE` + teardown;
   - `positionEncoding`: отсутствует или `"utf-16"` → ок; любое иное значение (включая
     `"utf-8"`/`"utf-32"`) → `LSP_UNSUPPORTED_ENCODING`, teardown без retry;
   - отправляем уведомление `initialized` `{}`; capabilities сохраняются в инстансе.
4. Ошибка/таймаут initialize → teardown и не кладём инстанс в пул (иначе каждый
   следующий запрос мгновенно получит ту же ошибку).

**Запрос (`Query`):**

1. Дождаться очереди инстанса (один запрос за раз; очередь ctx-aware: отмена/таймаут
   ожидания в очереди выходит сразу, не дожидаясь чужого зависшего запроса). Разные
   инстансы (разные серверы/корни) работают параллельно.
2. Проверить capabilities: операция заявлена (`true` или объект в
   `definitionProvider`/`referencesProvider`/`implementationProvider`/`hoverProvider`),
   transient open/close поддержан (`textDocumentSync`: число 1 или 2, либо объект с
   `openClose: true`); иначе `LSP_UNSUPPORTED_OPERATION` (без `didOpen`).
3. Свежее чтение текста исходника (уже внутри очереди, чтобы увидеть актуальные байты):
   путь относительно `canonicalWorkspace` или абсолютный внутри него; containment через
   `os.OpenRoot(canonicalWorkspace)` + `O_RDONLY|O_NONBLOCK`, только regular-файл,
   UTF-8 без NUL, размер ≤ 4 MiB (`maxDocumentBytes`), symlink наружу отклоняется;
   иначе `LSP_FILE_OUTSIDE_WORKSPACE` / ошибка чтения.
4. `textDocument/didOpen` `{textDocument: {uri, languageId (из карты расширений), version: 1, text}}`.
5. Запрос по операции:
   - `goToDefinition` → `textDocument/definition`;
   - `findReferences` → `textDocument/references` с `context: {includeDeclaration: true}`
     (объявления всегда входят, флага у модели нет);
   - `goToImplementation` → `textDocument/implementation`;
   - `hover` → `textDocument/hover`.
   Параметры: `textDocument.uri`, `position` (0-based UTF-16 из seam).
6. В `finally`, если инстанс жив: `textDocument/didClose` `{textDocument: {uri}}`
   (ошибка записи didClose не заменяет результат, но помечает инстанс к teardown).
7. Нормализация результата (`translate.go`):
   - navigation: `null`/`[]` → пустой список; `Location` → один; массив `Location` и/или
     `LocationLink` → `LocationLink` берёт `targetUri` + `targetSelectionRange`;
     не-object/невалидные координаты (не целые ≥ 0) → `LSP_MALFORMED_RESPONSE`;
   - hover: `null` → nil; `MarkupContent {kind: markdown|plaintext, value}`; строка
     `MarkedString`; объект `{language, value}` → fenced code block; массив
     `MarkedString` склеивается через пустую строку; пустой текст → nil; кривые формы →
     `LSP_MALFORMED_RESPONSE`.

**Transport failure и retry:** при `LSP_SERVER_EXITED`, `LSP_PROTOCOL_ERROR`,
`LSP_MESSAGE_TOO_LARGE` после успешного initialize допускается **один** повтор
read-only запроса на свежем процессе (старый инстанс предварительно завершён и удалён из
пула). Ошибки спавна/initialize, `LSP_UNSUPPORTED_*`, `LSP_MALFORMED_RESPONSE`,
`LSP_SERVER_ERROR`, таймаут и отмена не повторяются.

**Teardown (`Close`/ошибка/замена конфигурации):**

1. идемпотентен (`sync.Once`), отклоняет очередь/новые запросы;
2. best-effort graceful: `shutdown` (request, таймаут 5 с) → `exit` (notification),
   ожидание выхода процесса с ограничением (2 с);
3. затем принудительно: `SIGTERM` группе процессов, короткий grace, `SIGKILL`
   (`Kill(-pid)`), закрытие пайпов, ожидание горутин/`cmd.Wait` (без зомби и без
   висящих дочерних процессов сервера, например `tsserver`), ограниченный `WaitDelay`.

### 4. Пул и сервис (`service.go`, `pool.go`-логика внутри адаптера)

- `Service` создаётся на Native runtime (провайдером PLAN1 на `ToolBuild`) и владеет:
  - функцией загрузки эффективных конфигов `load func(context.Context) ([]app.LSPServer, error)`;
  - последним снимком конфигов и картой `route: extension → (server, languageId)`;
  - пулом `map[poolKey]*instance`, где `poolKey = {serverName, configFingerprint, canonicalWorkspace}`;
  - мьютексом пула/таблицы маршрутов.
- Выбор сервера — по финальному расширению файла: нижний регистр, ведущая точка обязательна,
  имя файла/каталога разбирается по `/` и `\`, dotfile без расширения (`.bashrc`) и файл
  без точки не матчатся, `foo.d.ts` → `.ts`. Расширения между включёнными серверами
  уникальны (конфликт — ошибка `Prepare`, см. ниже).
- `Query`: найти маршрут (нет → `LSP_UNAVAILABLE`), канонизировать workspace
  (`filepath.Abs` + `EvalSymlinks`, проверить, что это директория), получить/создать
  инстанс в пуле (single-flight под мьютексом, чтобы два параллельных вызова не
  запустили два процесса), выполнить запрос; при транспортной ошибке инстанс удаляется
  из пула и делается один retry по правилам выше.
- **Жизненный цикл:** процессы создаются лениво при первом запросе и живут до
  `Prepare` с изменившейся конфигурацией или до `Close` runtime/фабрики. При
  `Prepare` перечитываются эффективные конфиги; для серверов, которых больше нет или у
  которых изменились команда/args/env/расширения, соответствующие инстансы закрываются
  и удаляются; новые конфиги применяются со следующего запроса. Инстанс, чей процесс
  сам вышел/упал, помечается мёртвым и удаляется при следующем обращении/ошибке.
  Idle-TTL в v1 нет (процесс живёт не дольше Native runtime).
- В `Close()` закрываются все инстансы пула и запрещаются новые запросы.
- Источник `workspaceRoot`: `ToolBuild.Request.Cwd` (для worktree-сессии это каталог
  worktree, для чата — каталог чата). Отдельного `workspaceRoot` от модели нет;
  смена cwd сессии = новый ключ пула.

### 5. Кэш и инвалидация

- **Результаты запросов не кэшируются**: ответы зависят от изменяющихся файлов и
  состояния индекса сервера; модель и так получает свежий результат. Никакого TTL-кэша
  местоположений/hover в v1.
- **Кэшируется только состояние процесса**: инициализированный инстанс, его capabilities
  и negotiated encoding в пуле `(сервер, конфиг, корень)`.
- **Свежесть документа**: каждый запрос читает файл с диска заново и делает transient
  `didOpen` version 1 полным текстом → запрос → `didClose`; между запросами документ в
  сервере не хранится, `didChange`/LRU не нужны.
- **Инвалидация пула**:
  - изменение/удаление/выключение сервера в настройках → `Prepare` (в начале хода, как
    `mcpclient.Dynamic`) сравнивает снимки, закрывает затронутые инстансы, перестраивает
    таблицу расширений и `Definitions` (`lsp` появляется/исчезает); возвращённые
    `changed`-имена инвалидируют session grants (для `lsp` approval не нужен, но
    контракт соблюдается); при конфликте расширений `Prepare` возвращает ошибку
    (notice в транскрипте) и `lsp` скрывается на этот ход;
  - смена `Cwd`/worktree → другой ключ пула; старые инстансы закрываются при `Close`
    runtime;
  - `Prepare`/`Close` не вызываются конкурентно с `Execute` одного runtime (ход
    последовательный); разные сессии имеют независимые пулы.
- Сервер, который индексирует проект сам (gopls/rust-analyzer), может видеть изменения
  на диске с задержкой; это ограничение самого сервера, не кэша go-chamber.

### 6. Координаты и UTF-16

- Модель передаёт **one-based** `line` и `character` в UTF-16 code units; инструмент
  проверяет положительные целые (минимум 1) и вычитает 1 при переводе в zero-based seam.
  Обратно к модели все `line`/`character` в locations/hover добавляют 1.
- Никаких преобразований UTF-16 ↔ руны/байты клиент не делает: строки JSON уже
  Unicode, а координаты — это номера UTF-16 code units по спецификации LSP. Поэтому
  «символьная колонка» для суррогатных пар (эмодзи/редкие CJK) не считается — важно
  только договориться с сервером.
- Клиент заявляет только `general.positionEncodings: ["utf-16"]`; сервер вернул
  `positionEncoding` ≠ `utf-16` → `LSP_UNSUPPORTED_ENCODING` и teardown без повторов.
- Проверки границ (строка за EOF, отрицательные/дробные значения) — на входе инструмента;
  клиент не «подправляет» позицию к ближайшему символу: промах модели возвращает пустой
  результат сервера (`No results.`).

### 7. Конфигурация language servers

Тип в `internal/app/native_lsp.go` (JSON для API, репозитория и UI):

```go
type LSPServer struct {
    Name       string            `json:"name"`
    Enabled    bool              `json:"enabled"`
    Scope      string            `json:"scope,omitempty"` // "personal" | "project" в ответе API
    Command    string            `json:"command"`
    Args       []string          `json:"args,omitempty"`
    Extensions map[string]string `json:"extensions"`          // ".go" -> "go"
    Env        map[string]string `json:"env,omitempty"`       // CHILD_VAR -> HOST_ENV_NAME
}

type NativeLSPList struct {
    Project string      `json:"project,omitempty"`
    Servers []LSPServer `json:"servers"`
}
```

- **Scope и хранение**: как у MCP — `personal` (`project=""`) и `project` (канонический
  корень репозитория сессии через `SessionRepo` + `projectRoot`, с учётом worktree repo).
  `Effective(ctx, sessionID)` собирает personal → project по имени (project перекрывает
  personal; запись с `enabled: false` скрывает сервер с тем же именем), оставляет
  только включённые, возвращает отсортированными по имени. Без открытой сессии/папки
  project scope недоступен (ошибка как у MCP).
- **Валидация** (`ErrNativeLSP`, 400):
  - `name`: `^[a-z0-9_-]{1,32}$` (код `mcpName`, не дублируем regex);
  - `command`: непустой, без ведущих/хвостовых пробелов, без NUL, ≤ 1024; запускается
    без shell (как аргумент процесса, не строка shell-команды);
  - `args`: ≤ 32, каждый ≤ 4096, без NUL;
  - `extensions`: 1..32 записей; ключ нормализуется к нижнему регистру и ведущей точке,
    допустим `^\.[^./\\]+$` (не пустой, без разделителей/точек внутри кроме ведущей),
    язык `^[A-Za-z0-9_+-]{1,64}$`; дубликаты после нормализации — ошибка; конфликт
    расширений между разными включёнными серверами ловится в `Effective`/`Prepare`;
  - `env`: ≤ 32, имена ключа и значения `^[a-zA-Z_][a-zA-Z0-9_]*$` (значение — имя
    переменной окружения хоста, не значение секрета; в SQLite/логах/UI секретов нет;
    отсутствующая переменная хоста — ошибка запуска сервера);
  - общий размер одной записи ≤ 64 KiB (как разумный предел тела), серверов на scope ≤ 64.
- **Root**: канонический `Cwd` сессии (worktree/чат — соответствующий каталог), не
  задаётся моделью и не хранится в конфиге. `rootUri`/`workspaceFolders` — производные.
- **Язык документа**: `languageId` берётся из `Extensions[ext]` выбранного сервера и
  уходит только в `didOpen` для синхронизации документа; на выбор сервера не влияет
  (выбор уже произошёл по расширению).
- **Стартовая конфигурация из файла** (как `-native-mcp`): в v1 не добавляем отдельный
  флаг; если понадобится для headless/скриптов — отдельный открытый вопрос. Настройка
  только через SQLite/HTTP/UI.
- **Дефолтных серверов нет**: пустой список = инструмента `lsp` нет в `Definitions`
  (golden-набор инструментов Native без настроек не меняется). Прямой вызов `lsp` при
  отсутствии серверов — `unknown tool "lsp"` (как для отключённого инструмента).

### 8. Ограничения и безопасность

- **Trust boundary**: сервер — доверенная локальная команда владельца (как MCP-сервер
  или `bash`), запускается от пользователя ОС без sandbox; проект может влиять на
  поведение сервера (конфиги проекта, плагины), как при открытии проекта в редакторе.
  UI/документация прямо это говорят. Автоустановки серверов и запуска команд из
  результатов сервера нет.
- **Без shell**: `exec.Command(command, args...)`, `cmd.Dir = workspace`, никакой
  интерполяции аргументов модели в команду/args. Модель не может выбрать сервер, корень
  или команду — только `operation`, `file_path`, `line`, `character`.
- **Файловая граница**: единственный читаемый файл — regular UTF-8 ≤ 4 MiB внутри
  канонического workspace (symlink-выход за корень отклоняется через `os.OpenRoot` и
  проверку canonical path); каталоги/FIFO/устройства/бинарники отклоняются до спавна.
  Сервер может вернуть URI вне workspace — такие локации только отображаются как
  абсолютный путь/URI и никогда не открываются и не читаются go-chamber.
- **Никаких правок**: клиент не поддерживает `didChange`/`didSave`/`applyEdit`; запросы
  сервера `workspace/applyEdit`/`workspace/executeCommand` отклоняются JSON-RPC ошибкой.
- **Секреты**: в SQLite только имена env-переменных хоста; значения подставляются в
  дочерний процесс при спавне, не попадают в ошибки, HTTP/UI, историю и модель. stderr
  tail ограничен 64 KiB и не логируется; при формировании текста ошибки сервера
  исключаем подставленные значения env из tail (простая замена значений на `***`) —
  чтобы сервер, печатающий окружение, не слил секрет в транскрипт.
- **Лимиты памяти**: заголовок 64 KiB, сообщение 16 MiB, документ 4 MiB, stderr 64 KiB,
  число pending не ограничено жёстко, но каждый запрос ограничен таймаутом, а
  одновременных запросов на инстанс максимум один.
- **Процессы**: отдельная process group, убийство группы при teardown, bounded
  shutdown/SIGTERM/SIGKILL, ожидание `Wait`; `Close` идемпотентен и не оставляет зомби.
  Жёсткое `SIGKILL` самого go-chamber может оставить сервер (смягчается `processId` и
  закрытием stdin — большинство серверов завершаются по EOF); документируется.
- **Read-only/approval**: `lsp` — read-only инструмент, `NeedsApproval = false`,
  разрешён в `read-only` режиме и review (он ничего не пишет). Permission rules
  применяются как обычно: для `lsp` ресурс — путь из `file_path` (рядом с
  `read`/`write`/`edit`/`ls` в `NativePermissionRules.resources`), так что personal/
  project-правило `deny lsp <path>` работает; полный доступ/одобрения не требуются.

### 9. Модель-инструмент `lsp`

Один инструмент (провайдер `lsp`, группа `lsp`), схема:

```json
{
  "type": "object",
  "properties": {
    "operation": {
      "type": "string",
      "enum": ["goToDefinition", "findReferences", "goToImplementation", "hover"],
      "description": "goToDefinition, findReferences, goToImplementation, or hover."
    },
    "file_path": {
      "type": "string",
      "description": "The source file to query, relative to the workspace or absolute."
    },
    "line": {
      "type": "integer",
      "minimum": 1,
      "description": "One-based line of the cursor."
    },
    "character": {
      "type": "integer",
      "minimum": 1,
      "description": "One-based UTF-16 column of the cursor."
    }
  },
  "required": ["operation", "file_path", "line", "character"],
  "additionalProperties": false
}
```

Описание инструмента: `Query a language server for precise code navigation. operation is
one of goToDefinition, findReferences, goToImplementation, hover. line and character are
one-based UTF-16 cursor coordinates. findReferences includes the declaration. Use
grep/read for ordinary navigation; use lsp when textual matches are ambiguous or before
a change requires precise definitions, implementations, or references.` (компактная
подсказка про координаты и предпочтение grep/read живёт в description, чтобы не менять
сборку системного prompt; при наличии optional-хука инструкций в PLAN1 её можно
продублировать отдельной строкой).

**Валидация и исполнение (`tool.go`):**

- строгий разбор аргументов (`DisallowUnknownFields`), операция только из четырёх,
  `file_path` после trim не пуст, `line`/`character` — целые ≥ 1; ошибки —
  `LSP_INVALID_ARGS`/`invalid tool arguments`;
- перевод координат: `position = {line: line-1, character: character-1}`;
- `WorkspaceRoot` = cwd сессии из `ToolBuild` (нет → `LSP_WORKSPACE_REQUIRED`);
- вызов `LspService.Query(ctx, ...)`; общий таймаут инструмента — 60 с
  (`Tool.Timeout = 60s` по контракту PLAN3 или внутренний `context.WithTimeout` 60 с,
  если PLAN3 ещё не влит). Время включает ожидание очереди, initialize, didOpen, запрос,
  didClose и пересоздание инстанса;
- **форматирование locations**: сгруппировать по файлу (порядок файлов — первый
  встреченный, внутри — в порядке сервера), URI `file:` внутри `WorkspaceURI`
  превращать в workspace-relative путь (разделители `/`), вне — в абсолютный путь,
  не-`file:` и битый URI — как есть; строка `path:line:character` (one-based).
  Ограничения: сначала `maxLocations = 100` (далее строка
  `… N more locations omitted (limit 100).`), затем общий размер результата ≤ 16 000
  символов (обрезка по границе руны + маркер `… locations truncated (limit 16000
  characters).` внутри лимита). Пусто → `No results.`;
- **форматирование hover**: `hover == nil` или пустой текст → `No hover information.`;
  иначе нормализованный текст, урезанный до 16 000 символов с маркером в лимите;
- ошибки возвращаются как обычная ошибка инструмента (`Tool error: [LSP_...] ...`),
  item помечается failed, результат коммитится в историю.

**Интеграция в Native tool set и settings:**

- Провайдер `internal/adapters/lsp` реализует `app.ToolProvider` (имя `lsp`, группа
  `lsp`), `Build` получает `ToolBuild` с `Request.SessionID`/`Cwd` и функцией загрузки
  настроек (из `NativeLSPSettings.Effective`); биндинг отдаёт `Tool{Spec, Group:"lsp",
  NeedsApproval: func(...) bool { return false }, Timeout: 60s, Execute}`.
- Встроенные tool sets PLAN1: `lsp` входит в `default`, `coding`, `read-only`;
  не входит в `orchestration`, `knowledge`, `mcp`. Группа включается только когда
  провайдер вернул хотя бы один инструмент (при пустых настройках `Definitions` пуст —
  поведение существующих сессий/пресетов не меняется).
- `Prepare(ctx)`: перечитывает `Effective`; при изменении состава/полей закрывает
  затронутые инстансы, пересобирает маршруты и каталог `lsp`; возвращает `["lsp"]`
  при появлении/исчезновении инструмента (или изменении схемы/описания), иначе пустой
  список. Ошибка загрузки/конфликт расширений → ошибка (notice в транскрипте, как
  MCP), `lsp` не предлагается, пока ошибка не исправлена. `Close()` закрывает пул.
- `NativeRuntime`/`factory.go` не переписываются: провайдер регистрируется в
  `Extensions` в `cmd/go-chamber/main.go` (плюс переходная обёртка над базовыми tools
  по образцу `mcpclient.Dynamic`, если этапы PLAN1 и PLAN4 мержатся раздельно).
- Permission rules: `NativePermissionRules.resources` обрабатывает `lsp` как путь
  (`file_path`), с нормализацией/канонизацией как у `read`.
- Поведение при отсутствии настроек: `lsp` отсутствует в `Definitions`; golden-тест
  набора инструментов Native не меняется.

## Изменения по слоям

| Слой / файл | Что меняется |
|---|---|
| `internal/domain` | без изменений (нет новых доменных инвариантов/событий) |
| `internal/app/lsp.go` (новый) | `LspOperation`, `LspPosition`, `LspRange`, `LspLocation`, `LspHover`, `LspQuery`, `LspResult`, `LspService`, `LspError` и коды |
| `internal/app/native_lsp.go` (новый) | `LSPServer`, `NativeLSPList`, `NativeLSPRepo`, `NativeLSPSettings` (`List`/`Effective`/`Save`/`Delete`), валидация, `ErrNativeLSP` |
| `internal/app/native_permission_rules.go` | ресурс пути для `lsp` рядом с `read`/`write`/`edit`/`ls` |
| `internal/app/tool_registry.go` (PLAN1) | встроенные наборы включают группу `lsp` там, где перечислены группы (если наборы собираются из зарегистрированных групп — без правок) |
| `internal/adapters/lsp/` (новый) | `framing.go`, `connection.go`, `instance.go`, `service.go` (пул/маршруты), `translate.go` (capabilities/нормализация/URI/расширения), `source.go` (чтение исходника через `os.OpenRoot`), `tool.go` (провайдер PLAN1 + инструмент `lsp`), тесты |
| `internal/adapters/sqlite/native_lsp.go` + `migrations/0057_native_lsp.sql` | таблица и репозиторий `NativeLSP()` |
| `internal/adapters/http/native_lsp.go`, `server.go` | `Config.NativeLSP`, маршруты `GET /api/native/lsp`, `PUT/DELETE /api/native/lsp/{scope}/{name}`, подключение `nativeLSPRoutes()` |
| `cmd/go-chamber/main.go` | создание `nativeLSPSettings`, регистрация провайдера `lsp` в `Extensions`/factory, передача `NativeLSP` в `httpapi.Config` |
| `web/src/lib/api.ts` | типы `LSPServer`/`NativeLSPList`, `listNativeLSP`, `saveNativeLSP`, `removeNativeLSP` |
| `web/src/components/shell/NativeLSPSettings.tsx` (новый) | список/форма создания-редактирования-удаления серверов, scope, enabled, command/args/extensions/env, ошибки |
| `web/src/components/shell/settingsCatalog.ts`, `SettingsPages.tsx` | пункт «Language servers (LSP)» в `integrations`, рендер компонента |
| `docs/native-runtime.md` | раздел «LSP-навигация»: настройка серверов, операции/координаты, лимиты, безопасность, ограничения |
| тесты | unit/race/contract/HTTP/sqlite/Vitest/Playwright + фикстуры `e2e/fixtures/native-lsp-stdio.mjs` |

### Формат хранения настроек

Миграция `internal/adapters/sqlite/migrations/0057_native_lsp.sql` (номер после PLAN1
`0053`/`0054`, PLAN2 `0055`, PLAN3 `0056`; при мерже веток сверить последовательность
по `TestMigrationsAreNumberedInSequence`):

```sql
CREATE TABLE native_lsp_servers (
    project TEXT NOT NULL,
    name TEXT NOT NULL,
    body TEXT NOT NULL,
    PRIMARY KEY (project, name)
);
```

`project` — `""` для personal или канонический корень репозитория для project. `body` —
JSON `app.LSPServer` (name, enabled, scope, command, args, extensions, env). Репозиторий
`Store.NativeLSP()` реализует `ListNativeLSP(ctx, project)`, `SaveNativeLSP(ctx, project,
entry)`, `DeleteNativeLSP(ctx, project, name)` — один-в-один с `sqlite/native_mcp.go`.
Секретов в таблице нет (только имена env-переменных).

### HTTP API

- `GET /api/native/lsp?session=<id>` → `{project, servers: [...]}`: personal + project
  (project — только при открытой сессии с проектом), как `GET /api/native/mcp`.
- `PUT /api/native/lsp/{scope}/{name}?session=<id>` — тело `app.LSPServer` (name/scope
  берутся из URL, как у MCP), валидация → 400 `errorBody`, успех → обновлённый список.
- `DELETE /api/native/lsp/{scope}/{name}?session=<id>` → обновлённый список.
- Всё под существующей auth-middleware; `decode` ограничивает тело 1 MiB.
- Неизвестный scope/сессия без project → 400 (`ErrNativeLSP`/`ErrSessionNotFound`
  через `s.fail`), невалидный JSON → 400 существующим `decode`.

### Web UI

- `NativeLSPSettings.tsx` по образцу `NativeMCPSettings.tsx`: список записей
  (personal/project, имя, command, расширения, статус enabled), кнопки Add/Edit/Delete,
  форма: имя, scope, enabled, command, args (по строке на аргумент), extensions
  (строки `.ext=languageId`), env (строки `CHILD=HOST_VAR`), подсказка про отсутствие
  sandbox и env-ссылки, пустое состояние с объяснением, что сервер не устанавливается
  автоматически и что изменения применяются со следующего шага/хода (`Prepare`).
- `settingsCatalog.ts`: `['lsp', 'Language servers (LSP)', 'language server go to definition
  references hover implementation code navigation']` в `integrations`; `SettingsPages.tsx`
  добавляет `<NativeLSPSettings />` рядом с MCP/permissions.
- Без CDN и новых npm-зависимостей; стили/паттерны существующих форм.

## Этапы реализации

Каждый этап начинается с падающего теста (TDD), заканчивается зелёными целевыми
тестами и не ломает существующие сценарии.

### 1. Протокольный слой без процессов

- Тесты `internal/adapters/lsp/framing_test.go`, `translate_test.go`:
  - кодирование/декодирование `Content-Length`: несколько сообщений в одном чанке,
    побайтовая разбивка, `\r\n\r\n`, регистр заголовков, лишние заголовки;
  - ошибки: нет `Content-Length`, отрицательный/нечисловой, заголовок > 64 KiB без
    разделителя, тело > 16 MiB (без аллокации), битый JSON, обрыв потока;
  - нормализация `Location`/`LocationLink`/массивов/`null`/мусора; hover
    `MarkupContent`, строка, `{language,value}`, массив, пустой/null, мусор;
  - capabilities (`bool`/объект/отсутствие), `textDocumentSync` числа 0/1/2 и объект
    `openClose`, `positionEncoding` отсутствует/`utf-16`/`utf-8`, final extension
    (`.d.ts`, `.TS`, dotfile, backslash-путь), file URI build/parse/relativization
    (пробелы, не-ASCII, percent-encoding, внешний путь, не-`file:` URI).
- Реализовать `framing.go`, `translate.go`, `app/lsp.go`.
- Готово, когда: pure-тесты зелёные, пакет не запускает процессов, `go test
  ./internal/app ./internal/adapters/lsp` проходит.

### 2. Настройки LSP: app + SQLite + HTTP

- Тесты `internal/app/native_lsp_test.go`, `sqlite/native_lsp_test.go`,
  `http/native_lsp_test.go`:
  - валидация всех полей/лимитов/дубликатов расширений/env; `ErrNativeLSP`;
  - scope personal/project, перекрытие project над personal, `enabled:false` скрывает,
    сортировка, отсутствие project без сессии;
  - миграция 0057: свежая БД и апгрейд с 0056 с сохранением данных; repo CRUD;
  - HTTP auth, GET/PUT/DELETE, 400 на невалидное тело/имя/scope, ответ со списком,
    project scope по `?session=`.
- Реализовать `app/native_lsp.go`, `sqlite/native_lsp.go` + миграцию, `http/native_lsp.go`,
  проводку в `server.go`.
- Готово, когда: тесты app/sqlite/http зелёные, существующие MCP/settings маршруты не
  изменились, `TestMigrationsAreNumberedInSequence` проходит.

### 3. Stdio-клиент, инстанс, пул, сервис

- Тесты `internal/adapters/lsp/{connection,instance,service}_test.go` с фейковым
  LSP-процессом (Go test-хелпер, перезапускающий `os.Args[0]` в режиме фейкового сервера
  через env/аргументы; без внешних бинарей и сети):
  - initialize: capabilities, `rootUri`/`workspaceFolders`, UTF-16 accept/reject,
    malformed result, timeout, сервер умер до ответа;
  - запросы всех четырёх операций: `didOpen` с верным `languageId`/текстом, метод и
    params (`includeDeclaration: true` для references), `didClose` в finally,
    нормализация Location/LocationLink/Hover/null/пустых;
  - server→client: `workspace/configuration` (массив null), lifecycle no-op, отказ
    `workspace/applyEdit`/`executeCommand`/неизвестных, ответ с сохранением string-id;
  - отмена/таймаут: `$/cancelRequest`, игнорирующий отмену сервер убивается по grace,
    отмена в очереди за зависшим запросом выходит сразу; повторный запрос после
    зависания создаёт новый процесс;
  - падение/выход/битый framing/большое сообщение/закрытый stdin → ошибки с кодами,
    bounded stderr tail без env-секретов; один retry read-only на транспортную ошибку
    после успешного initialize; без retry на spawn/initialize/unsupported/malformed;
  - shutdown/exit: graceful, эскалация SIGTERM/SIGKILL, process group (дочерний helper
    не остаётся), `Close` идемпотентен, гонка `Close` с активным запросом;
  - сервис: маршрутизация по расширению, конфликт расширений, разные корни/серверы
    параллельно, один инстанс на ключ (single-flight), `Prepare` закрывает изменённые/
    удалённые серверы, `Close` закрывает пул; race-тесты под `-race`.
- Реализовать `source.go`, `connection.go`, `instance.go`, `service.go`.
- Готово, когда: `go test -race ./internal/adapters/lsp/...` зелёный, тесты не оставляют
  процессов (проверка завершения PID/группы), зависший сервер не блокирует закрытие.

### 4. Инструмент `lsp`, провайдер и интеграция в Native

- Тесты `internal/adapters/lsp/tool_test.go`, `internal/adapters/native/*_test.go`
  (или runtime-тесты PLAN1):
  - схема/описание валидны, `additionalProperties:false`, enum операций, `NeedsApproval`
    false, в read-only разрешён; permission rule deny на `lsp` + путь работает;
  - one-based → zero-based conversion; ошибки аргументов (0/отрицательные/дробные/
    неизвестная операция/пустой путь/лишние поля);
  - путь вне workspace, `..`, symlink наружу, каталог/FIFO, не-UTF-8/NUL, файл > 4 MiB;
  - форматирование: группировка locations по файлам, one-based, относительный/абсолютный/
    не-file URI, `No results.`, `No hover information.`, лимит 100 локаций и 16 000
    символов с маркерами внутри лимита, hover-обрезка;
  - отсутствие настроек → `lsp` отсутствует в `Definitions`, вызов неизвестен;
  - `Prepare`: добавление/удаление/изменение сервера → каталог и определения меняются,
    старый сервер закрыт, changed-имена; `Close` закрывает пул;
  - интеграция с PLAN1-реестром: `lsp` включается в `default`/`coding`/`read-only`,
    не в `orchestration`/`knowledge`/`mcp`; golden-тест набора инструментов Native при
    пустых настройках совпадает с прежним;
  - Native runtime: model tool call `lsp` → Execute → результат в истории, ошибка →
    failed item; таймаут 60 с (интеграция с PLAN3, если влит).
- Реализовать `tool.go`, провайдер/адаптер PLAN1, регистрацию в
  `cmd/go-chamber/main.go`, ресурс пути в `native_permission_rules.go`.
- Готово, когда: Go-тесты `app`, `lsp`, `native`, `nativetools`, `http` зелёные под
  `-race`; существующие сценарии Native/ревью/permissions без изменений.

### 5. Web UI и документация

- Vitest: `api.test.ts` (новые вызовы/методы/URL/ошибки), `NativeLSPSettings.test.tsx`
  (загрузка, пустое состояние, добавление/редактирование/удаление, валидация полей
  клиентом и ошибки сервера, scope, парсинг args/extensions/env, сохранение),
  `SettingsDialog`/`settingsCatalog` (поиск «lsp» находит пункт), покрытие `src/lib`/
  `src/stores` ≥ 80%.
- Реализовать `api.ts`, `NativeLSPSettings.tsx`, `settingsCatalog.ts`,
  `SettingsPages.tsx`, обновить `docs/native-runtime.md`.
- Готово, когда: `cd web && npm run test:cov`, lint, `tsc -b` зелёные; существующие
  Playwright-тесты настроек/мобильной вёрстки не деградировали.

### 6. E2E и итоговая проверка

- Добавить `e2e/fixtures/native-lsp-stdio.mjs` — фейковый stdio LSP на Node: корректный
  framing, `initialize` с capabilities (`utf-16`, `textDocumentSync: 1`, все четыре
  провайдера), `didOpen`/`didClose`, детерминированные `definition` (Location),
  `references` (2 Location), `implementation` (LocationLink), `hover` (MarkupContent),
  `shutdown`/`exit`; режимы отказа через аргумент (например `crash`, `hang`, `utf8`).
- Playwright `e2e/tests/native-lsp.spec.ts` + ветки в `e2e/fixtures/native-provider.mjs`
  (фикстура модели вызывает `lsp` при промпте `native lsp probe ...` и проверяет
  `body.tools`):
  - без настроек: `lsp` отсутствует в `body.tools`; существующий сценарий работает;
  - через UI Settings → Integrations → Language servers настроить сервер (command
    `node`, args `fixtures/native-lsp-stdio.mjs`, `.go=go`, personal), создать/открыть
    Native-сессию с временным `.go`-файлом, отправить промпт: модель получает
    `lsp`-результат с `main.go:1:...`, hover, references; путь/координаты one-based;
  - read-only сессия может вызывать `lsp`; permission rule deny на `lsp` блокирует;
  - сервер с `crash`/`hang` даёт понятную ошибку инструмента и не вешает ход;
    после исправления/повторного запроса сервер перезапускается;
  - изменение/удаление сервера в настройках применяется со следующего хода (`Prepare`):
    инструмент исчезает/меняется;
  - очистка настроек/сессии в `finally`, без реальных LSP и сети.
- `docs/native-runtime.md`: настройка серверов, операции/координаты, лимиты, что не
  поддерживается (symbols/rename/правки/Windows), безопасность/без sandbox, ручной
  smoke с установленным `gopls`/`clangd` (не обязателен для CI).
- `make check` (линтеры, Go race-тесты, покрытие, tsc, полный Playwright).

## TDD-план

- **Unit (pure, быстрые):** framing (encode/decode, chunking, ошибки, лимиты),
  translate (capabilities, encoding, sync, Location/LocationLink/Hover, extension,
  URI/пути), валидация настроек, рендеринг locations/hover с лимитами, конвертация
  one-based/zero-based. Без процессов и I/O — запускаются первыми при каждом этапе.
- **Fake LSP contract (adapters/lsp):** один Go-хелпер-процесс (re-exec `os.Args[0]`
  по `TestHelperProcess`-паттерну) с режимами через env: normal, hang-init, hang-query,
  ignore-cancel, crash-mid, malformed-frame, oversized, garbage-stdout, bad-encoding,
  no-capability, server-request (`workspace/configuration`/`applyEdit`/unknown),
  slow-init, big-result, closed-stdin. Контрактные тесты прогоняют одинаковые ожидания
  lifecycle/ошибок для connection/instance/service. Для e2e — независимая Node-фикстура
  (как `native-mcp-stdio.mjs`), чтобы проверять реальную сборку бинарника и настройки из UI.
- **Race:** `go test -race ./internal/adapters/lsp/... ./internal/app/...`:
  параллельные запросы к одному инстансу (строгая сериализация, отсутствие
  перекрывающихся `didOpen`/`didClose`), к разным корням/серверам (параллель),
  `Close` во время запроса и очереди, `Prepare` + `Close`, отсутствие утечек горутин
  (проверка завершения процессов/`Wait`).
- **App/sqlite/http:** валидация, scope/merge, миграция 0057 fresh + upgrade с 0056,
  repo CRUD, HTTP auth/400/список, permission-ресурс `lsp` и его deny.
- **Tool/runtime:** схема/аргументы/пути/симлинки/размер/UTF-8, форматирование/лимиты,
  `NeedsApproval`/read-only/permission rules, скрытие при отсутствии серверов,
  `Prepare`/`Close`, золотой набор инструментов Native без LSP, интеграция с
  `NativeRuntime` (tool call → result/error → item/history) и реестром PLAN1.
- **Vitest:** API-клиент (методы/URL/тела/ошибки), `NativeLSPSettings` (загрузка,
  пустое состояние, add/edit/delete, валидация, scope, ошибки сервера), поиск в
  `settingsCatalog`; гейт покрытия ≥ 80% строк/ветвей для `src/lib`, `src/stores`,
  карточек запросов.
- **Playwright:** минимум один новый сценарий (`native-lsp.spec.ts`) с реальным
  сервером+фейковым LSP через UI настроек и Native-провайдер, плюс проверки
  отсутствия инструмента без настроек, read-only/deny и устойчивости к падению/зависанию;
  существующие `native-mcp`, `native-permission-rules`, `native-runtime-settings`,
  `complete`, `layout` и др. остаются зелёными. Детерминированно, без реальных
  подписок и сети.

## Риски, edge cases и обратная совместимость

### Процессы и протокол

- **Сервер не найден/не запускается** (нет бинарника, нет прав, не задана env-переменная,
  не директория workspace): `LSP_SPAWN_FAILED` с понятным сообщением и bounded stderr;
  инстанс не кэшируется как «готовый», следующий запрос пробует снова (после исправления
  настроек). Никаких бесконечных retry-циклов.
- **Сервер упал/вышел до или во время запроса:** `LSP_SERVER_EXITED` + stderr tail
  (секреты из env маскируются); все pending отклоняются сразу; инстанс удаляется из
  пула; после успешного initialize допускается один retry read-only запроса на новом
  процессе; повторное падение возвращает ошибку.
- **Сервер завис** (не отвечает на initialize, запрос или `shutdown`, игнорирует
  `$/cancelRequest`): срабатывают таймауты 20 с/60 с/5 с; отмена `$/cancelRequest` +
  grace 2 с; затем `SIGTERM`/`SIGKILL` process group, evict из пула; блокирующая запись
  в stdin разблокируется закрытием пайпов. Ход/инструмент не зависает.
- **Сервер не инициализировался** (битый result, нет `capabilities`, не-UTF-16):
  teardown без помещения в пул; `LSP_MALFORMED_RESPONSE`/`LSP_UNSUPPORTED_ENCODING`
  без retry (иначе каждый запрос повторял бы ту же ошибку). Нет операции/transient
  open → `LSP_UNSUPPORTED_OPERATION`.
- **Битый поток/framing:** лишний вывод в stdout (логи вместо протокола), неверный
  `Content-Length`, гигантский заголовок/тело, битый JSON — фатальная ошибка соединения,
  процесс убивается, pending отклоняются; не пытаемся «ресинхронизировать» поток.
- **Большие ответы:** тело > 16 MiB отклоняется до аллокации; `initialize`/результаты
  декодируются в ограниченные структуры; модель получает максимум 100 локаций и
  ≤ 16 000 символов (маркеры внутри лимита), исходник > 4 MiB не открывается.
- **Server→client запросы:** отвечаем на configuration/lifecycle, отклоняем
  applyEdit/executeCommand/неизвестные; уведомления игнорируем; ответы пишутся под
  write-мьютексом, читающая горутина не блокируется на обработке.
- **Параллелизм:** один запрос на инстанс (очередь ctx-aware), разные инстансы
  параллельно; `Close`/смена конфигурации посреди очереди/запроса корректно отменяют и
  убивают процесс; `Close` идемпотентен.
- **Орфаны:** process group убивается при teardown; жёсткое убийство go-chamber может
  оставить сервер (смягчается `processId: os.Getpid()` и EOF stdin); документируется.

### Пути, URI, платформы

- **UNC/Windows:** go-chamber сейчас Unix-only по процессам, но URI-слой делаем
  переносимым: `file:///C:/...`, `file://server/share/...`, обратные слэши, регистр
  диска; на Unix UNC authority (непустой host, кроме пустого/localhost) не считаем
  локальным путём и не открываем — только отображаем URI/путь как есть. Windows-запуск
  процессов (Job Objects вместо `Setpgid`, отсутствие `unix.O_NONBLOCK` на Windows)
  вне рамок; при будущей поддержке Windows адаптер `lsp` должен получить
  платформенный `processGroup`-хелпер — пометить в docs/коде как ограничение.
- **Симлинки и канонизация:** workspace и файл канонизируются (`EvalSymlinks`), запрос
  допустим только внутри канонического корня; `WorkspaceURI` — канонический `file://`
  URI корня, relativization локаций идёт от него (а не от возможно симлинкового `Cwd`);
  `os.OpenRoot` защищает от гонки замены файла. Сервер может вернуть URI с иным
  percent-encoding/регистром — сравниваем пути, а не строки.
- **Необычные файлы:** каталог, FIFO, устройство, symlink наружу, не-UTF-8, NUL,
  > 4 MiB — понятные ошибки до спавна/запроса; dotfile/файлы без расширения не матчатся
  ни одним сервером (`LSP_UNAVAILABLE`).
- **Офисные/бинарные файлы** не поддерживаются как LSP-документы (только UTF-8 текст).
- **Сеть/секреты:** LSP-сервер не sandbox-ится и может обращаться к сети/диску как
  пользователь ОС — это ответственность владельца, как у MCP/bash; в UI/docs явно.

### Обратная совместимость

- Без настроенных LSP-серверов `lsp` отсутствует в `Definitions`: набор инструментов,
  golden-тесты, approval-политика и сценарии Native не меняются; пустой `default`/
  `read-only`/`coding` tool set даёт прежние инструменты.
- Новых изменений в существующих таблицах/сессиях/событиях/JSON-контрактах нет: только
  новая таблица `native_lsp_servers` (миграция 0057) и аддитивные HTTP-маршруты/UI;
  старые БД апгрейдятся без потери данных; `sessionCols` не меняется.
- Claude/Codex/OpenCode и MCP не затрагиваются; имя `lsp` не конфликтует с
  `mcp_<server>_<tool>` и встроенными инструментами; если PLAN1-пресет явно исключает
  `lsp` — инструмент скрыт (обычный фильтр по имени).
- Ошибка загрузки/валидации LSP-настроек не ломает ход и MCP: в `Prepare` возвращается
  ошибка (notice в транскрипте), остальные инструменты работают; при конфликте
  расширений `lsp` не предлагается до исправления.

## Открытые вопросы, зависимости, оценка сложности

### Открытые вопросы

1. Запуск с конфигурацией из файла (флаг `-native-lsp <file.json>` или аналог
   `-native-mcp`) — в v1 не делаем; решить, нужно ли для headless/PLAN6.
2. `initializationOptions`/`configuration` на сервер (clangd compile flags, настройки
   gopls и т.п.) — в v1 всегда `null`; можно добавить JSON-поле в `LSPServer` позже.
3. `processId`: `os.Getpid()` (выбран для локального orphan-cleanup) vs `null` (как в
   dsh для кросс-world); проверить на популярных серверах (gopls, pyright,
   typescript-language-server, rust-analyzer) и при проблемах переключить на `null` +
   документировать орфаны.
4. Общий пул серверов между сессиями/субагентами для экономии памяти vs изоляция на
   runtime (выбран v1); при необходимости — отдельный owner-refcount позже.
5. Idle-TTL/переиспользование сервера после простоя — не в v1.
6. Настраиваемые таймауты/лимиты (60 с/20 с/4 MiB/16 MiB/16 000 символов) —
   фиксированы в v1; выносить в настройки только по запросу.
7. Пресеты популярных серверов в UI (подсказка command/args/extensions, без установки)
   — приятное, но не обязательное расширение; в v1 пустая форма.
8. Нужен ли `lsp` в `orchestration`/reviews — сейчас доступен в `default`/`coding`/
   `read-only`, а review/read-only и так его получают через read-only-набор.

### Зависимости

- **Обязательно:** PLAN1 (реестр инструментов/`ToolProvider`, группы/tool sets,
  `Prepare`/`Close`, оформление настроек; переходная обёртка над `NativeTools`, если
  мерж раздельный).
- **Желательно/координировать:** PLAN3 (`Tool.Timeout` — `lsp` объявляет 60 с; без него
  внутренний таймаут); номер миграции после PLAN2 `0055` и PLAN3 `0056` (`0057`).
- **Не требуется:** PLAN2, новые Go-модули (только stdlib + уже подключённые `x/sys`),
  новые npm-пакеты, Node в рантайме (Node только как e2e-фикстура, как уже в e2e).
- **Соседство:** `NativeMCPSettings`/UI-формы — образец, не зависимость.

### Оценка сложности

| Часть | Сложность | Основной риск |
|---|---|---|
| Framing/translate/URI/валидация | S–M | тонкости percent-encoding/UTF-16/Windows-like путей |
| Stdio JSON-RPC + lifecycle + teardown | L | зависшие серверы, корректное убийство process group, отмена/retry, гонки под `-race` |
| Пул/сервис/Prepare/Close | M | инвалидация при смене настроек, single-flight, отсутствие утечек |
| Инструмент `lsp` + провайдер PLAN1 + permission | M | форматирование/лимиты, границы workspace, интеграция с реестром Native |
| Настройки app/SQLite/HTTP | S | валидация/scope/миграция 0057 |
| Web UI + Vitest | S | парсинг args/extensions/env, покрытие 80% |
| E2E/фикстуры/документация | M | детерминизм без реальных LSP, сценарии падения/зависания/Prepare |
| **Итого** | **M–L (~4–6 дней одного разработчика, ~2000 строк продакшн-кода + тесты)** | в основном процессный lifecycle и таймауты |

## Резюме

- LSP в go-chamber — один read-only инструмент `lsp` (4 операции: definition,
  references, implementation, hover) поверх Go-порта `app.LspService` и нового адаптера
  `internal/adapters/lsp` на stdlib (stdlib JSON-RPC + `Content-Length` framing).
- Серверы настраиваются владельцем (scope personal/project, таблица `native_lsp_servers`
  миграцией 0057, CRUD HTTP `/api/native/lsp` и форма в Settings → Integrations);
  автоустановки и встроенного каталога нет, env хранится только ссылками на переменные.
- Модель работает с one-based UTF-16 координатами; seam — zero-based UTF-16; сервер
  выбирается по расширению файла; root — канонический cwd сессии; результат свежий
  (transient `didOpen` → запрос → `didClose`), кэшируются только процессы.
- Жизненный цикл: ленивый запуск, `initialize`/`initialized`/`shutdown`/`exit`,
  сериализация запросов на инстанс, process group kill при teardown, таймауты 20 с/60 с/
  5 с, `$/cancelRequest` + grace, один retry на транспортную ошибку, bounded
  сообщения/stderr/вывод (100 локаций, 16 000 символов).
- Безопасность: команда и args только из настроек (без shell), чтение только regular
  UTF-8 ≤ 4 MiB внутри workspace, никаких правок (`applyEdit` отклоняется), permission
  rules по пути, read-only режим разрешён, сервер не sandbox-ится (как MCP/bash).
- Интеграция через `ToolProvider` PLAN1 (группа `lsp`, наборы `default`/`coding`/
  `read-only`); при пустых настройках инструмент скрыт — обратная совместимость и
  golden-набор Native сохранены; `domain` и Claude/Codex/OpenCode не меняются.
- Тестирование: pure unit на framing/translate/валидацию, fake LSP helper-процесс для
  lifecycle/ошибок/race, sqlite/http/Vitest, Playwright-сценарий с Node-фикстурой LSP и
  UI настроек, включая crash/hang/Prepare.
- Сложность M–L (~4–6 дней), риск сосредоточен в процессе/таймаутах и корректной
  уборке; Windows-запуск вне рамок (URI-слой проектируется переносимым).
