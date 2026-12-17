# PLAN8 — Документы и UI-инспекторы

Связь с [PLAN.md](PLAN.md): пункт 8 макроплана, приоритет P2.
Зависимость от [PLAN7.md](PLAN7.md) — только для trajectory-инспектора (lossless-чтение
событий страницами и формат лога v1) и для включения feedback в экспорт сессии.
С [PLAN1.md](PLAN1.md) жёсткой зависимости нет: `document_convert`/`document_recalculate`
можно зарегистрировать в текущем `nativetools`, а при появлении `ToolRegistry` просто
перенести туда. С [PLAN2.md](PLAN2.md) пересечений нет: `document_render` в v1 не делаем
(см. ниже). С [PLAN6.md](PLAN6.md) пересечений нет.

## Цель и границы

Цель — закрыть разрыв «Preview и интеграция с редактором» из
`docs/native-openchamber-parity.md` в объёме, который нужен локальному single-user
веб-UI: дать владельцу просматривать файлы рабочей папки и офисные документы, видеть
пошаговую траекторию работы агента и оставлять обратную связь по ответам и сессии, не
ломая один Go-бинарник, офлайн-фронтенд, DDD/TDD и существующие API.

### Что входит

1. **Файловый браузер и превью** файлов рабочей папки сессии: дерево по одному уровню,
   Markdown, код, изображения (png/jpeg/gif/webp), PDF, статический HTML, Office
   (через рендер в PDF с текстовым fallback). Существующий диалог `FileViewer` и ссылки
   на файлы в транскрипте переиспользуются и расширяются.
2. **Office render/convert/recalculate**: единый сервис поверх опционально
   установленного системного LibreOffice (`soffice`): рендер в PDF для превью,
   конвертация и пересчёт формул для Native-инструментов; при отсутствии движка —
   понятный fallback без установки зависимостей во время работы.
3. **Trajectory-инспектор**: пошаговый журнал сессии по ходам (turn) и записям
   (сообщения, reasoning, инструменты, команды, файлы, субагенты, запросы),
   тайминги из timestamp событий, токены/стоимость там, где агент их сообщает,
   пагинация по ходам через read-пул SQLite.
4. **Feedback**: Like/Dislike и необязательный комментарий к завершённому ответу
   ассистента, а также оценка/комментарий к сессии; хранение в отдельной таблице
   SQLite, API, UI, участие в экспорте PLAN7; в контекст модели не попадает никогда.

### Что осознанно не входит

- Desktop-приложение, i18n, TTS/voice, IM, LiveShare, SSH, plugin marketplace, новые
  LLM-провайдеры, browser/computer use, workspace-write sandbox.
- Предпросмотр dev-сервера, передача DOM/снимков/ошибок агенту, встроенный браузер,
  интеграция с VS Code / open-in-app (это отдельная строка parity-таблицы и другая
  задача; для файлов v1 хватает просмотра и скачивания).
- Редактирование файлов в UI, файловый watcher/автообновление дерева, переименование/
  удаление, drag-and-drop, поиск по содержимому (см. открытые вопросы; поиск по имени
  переиспользует существующий `/api/sessions/{id}/complete/files`).
- `document_render` как инструмент Native, возвращающий PNG-страницы: для UI-превью
  достаточно PDF, а растеризация страниц требует отдельного PDF-растеризатора
  (Poppler и т.п.) и бюджета изображений модели.
- Waterfall/timeline-диаграмма с масштабированием, как в DSH Trajectory: в v1
  тайминги показываются в строках и инспекторе записи, без отдельной временной шкалы.
- Категории feedback (таксономия DSH), сравнение версий/optimistic concurrency
  нескольких вкладок, уведомления о feedback в реальном времени.
- WASM-сборка LibreOffice, загрузка движка из сети, кэширование в браузере.

### Поддерживаемые форматы

| Формат | Браузер/превью | Пояснение |
|---|---|---|
| `.md`, `.markdown`, `.mdx` | Markdown | `react-markdown`, `skipHtml`, GFM; относительные картинки/ссылки от папки документа |
| текст/код (существующий `textExts`) | `CodeView` + Shiki | лимит `PREVIEW_LIMIT` = 512 KiB, неизвестные расширения проверяются на NUL |
| `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp` | `<img>` | как сейчас; SVG остаётся download-only (активный контент) |
| `.pdf` | inline PDF | отдаётся через `GET /api/sessions/{id}/preview?path=…`, лимит 25 MiB |
| `.html`, `.htm` | sandboxed iframe | статический просмотр, скрипты/внешние ресурсы запрещены |
| Office (превью) | PDF через `soffice` | `doc/docx/xls/xlsx/ppt/pptx/odt/ods/odp`; при отсутствии движка — текст для 6 OOXML/ODF форматов, иначе download |
| Office (вложения из композера) | PDF через `soffice` + текущий `/text` fallback | существующие 6 форматов `office.Supports` не меняются |
| остальное | download | существующий контракт `/file` |

## Текущее состояние по коду

Факты по реальному коду (миграции 0001–0052):

### Файлы и превью

- `internal/app/sessionfiles.go`: `SessionFiles.Resolve` берёт `snap.Cwd` сессии,
  разрешает абсолютный/относительный путь (симлинки через `PathResolver`) и требует,
  чтобы реальный путь лежал под реальным `snap.Cwd`; ошибки `ErrFileNotFound`,
  `ErrFileOutsideSession`.
- `internal/adapters/http/files.go`: `GET /api/sessions/{id}/file?path=…` отдаёт
  изображения `png/jpeg/gif/webp` inline, известные текстовые расширения —
  `text/plain; charset=utf-8`, всё остальное (включая HTML и PDF) — attachment;
  на всех ответах `X-Content-Type-Options: nosniff` и
  `Content-Security-Policy: sandbox; default-src 'none'; img-src 'self'`.
  Каталогов, листинга, HTML/PDF/Office-превью нет.
- `internal/adapters/fsys/workspace_text.go`: `ReadWorkspaceFile` читает через
  `os.OpenRoot(cwd)`, проверяет `filepath.IsLocal`, `O_NONBLOCK`, regular-file и
  лимит. `internal/adapters/fsys/files.go`: `ListFiles` для `@`-подсказок
  (`git ls-files` или bounded walk, 10-секундный кэш, лимит 20 000) — это не листинг
  каталога для UI.
- `web/src/lib/files.ts`: `fileKind` знает только `image | markdown | text | download`;
  HTML сейчас `text`, PDF/Office — `download`; `fetchFile` читает ≤ 512 KiB и режет
  бинарные по NUL; `fileUrl`, `fileLine`, `filePath`.
- `web/src/components/markdown/FileLink.tsx`: `MdLink`/`FileViewer` — модальный
  `<dialog>` с превью изображения, markdown, кода (Shiki), снимка локального текста
  и извлечённого текста Office-вложения; `onRemove`, back-step на телефоне,
  restore-focus. `MdImage` показывает локальные картинки через `/file`, удалённые —
  только ссылкой; относительный путь картинки Markdown считается от корня сессии, а не
  от папки документа (ограничение).
- `web/src/components/changes/DiffPanel.tsx`, `ChangesWalkthrough.tsx` — панель
  Changes/diff; `WorkspaceFilePicker.tsx` — поиск файлов для вложения через
  `/complete/files`; дерева файлов нет.

### Office

- `internal/adapters/office/text.go`, `parts.go`: pure-Go извлечение текста из
  OOXML/ODF (`.docx`, `.pptx`, `.xlsx`, `.odt`, `.odp`, `.ods`) через `archive/zip` +
  `encoding/xml`; `MaxDocumentBytes = 10 MiB`, XML-лимит 16 MiB, лимит числа частей
  4096, защита от duplicate parts/external relationships; `Supports` — только эти 6
  расширений. Рендера, конвертации, пересчёта, PDF и legacy `.doc/.xls/.ppt` нет.
- `internal/adapters/http/office.go`: `POST /api/sessions/{id}/office?name=&mode=text|original`,
  `GET /api/sessions/{id}/office/{document}` (download), `/text` (извлечённый текст
  до 512 KiB); оригиналы в `dataDir/office/<session>/<32hex>.<ext>` (0700/0600).
  `internal/adapters/nativetools/tools.go` `read` извлекает текст Office через
  `office.Extract` (512 KiB) и умеет читать абсолютные пути из `ReadRoots`
  (включая `officeDir/<session>` и `OutputDir`). `internal/app/native_office_files.go`
  валидирует `@office(...)` маркеры; форк/хендофф копируют оригиналы.
- `internal/adapters/fsys/session_files.go`: `EraseSession` удаляет
  `images/`, `office/`, `outputs/`, `transcripts/` сессии. `outputs/<session>` уже
  используется для полного вывода длинных shell-команд и читается `read`.
- `docs/native-openchamber-parity.md`: в строке Preview есть только «Панель Changes и
  просмотр файлов»; dev-server preview/браузер/VS Code — вне задачи.

### События, usage и диагностика

- `internal/domain/event.go`: `Event{Seq, SessionID, Type, …}` — **timestamp отсутствует**.
  Типы: `session.state/removed/multi-run`, `turn.started/ended`, `item.updated`,
  `text.delta`, `request.opened/resolved`, `subagent.spawned`, `quota`, `usage`,
  `session.title`, `background.work`, `goal`, `review.*`, `session.queue`.
- `internal/domain/item.go`: `ItemKind` — 11 видов (`user_message`, `assistant_message`,
  `reasoning`, `tool_call`, `command`, `file_change`, `subagent`, `plan`, `error`,
  `hook`, `decision`), статусы `pending/streaming/completed/failed/stopped`,
  `TurnID`, `ParentItemID`, `Name`, `Input json.RawMessage`, `Text`, `Path/Diff`,
  `ExitCode`, `AgentID`, `Images`, `Origin`, `OutlivesTurn`. У `Item` тоже нет
  собственных start/end timestamp — только порядок событий.
- `internal/adapters/hub/hub.go`: `Publish` под `mu` назначает `Seq`, пишет `body` в
  SQLite и рассылает подписчикам; `NewLogged`/`LogBufferSize`; ошибки персиста
  логируются. Единая точка, где можно проставить `Event.At` при публикации.
- `internal/adapters/sqlite/events.go`: таблица `events(session_id, seq, type, item_id,
  text, body)` `WITHOUT ROWID`; `History`/`HistoryPage` (хвост, исключает
  `quota/session.state/usage`, склеивает seed-события), `Requests`, `LastSeq`,
  FTS `messages_fts`. Неполный lossless-ридер для trajectory уже есть в PLAN7
  (`SessionLogPageReader.ReadEvents(ctx, session, after, limit)`, read-пул).
  Частичный индекс `events_state(session_id, type, seq) WHERE type IN
  ('session.state','turn.started','turn.ended','usage')` уже подходит для поиска
  границ ходов.
- `internal/domain/quota.go`: `TurnResult` несёт `CostUSD`, `InputTokens`,
  `OutputTokens`, `IsError`, `Stopped`, `InterruptionReason`, `Error`, `Text`;
  `Usage` — `InputTokens/OutputTokens/TotalTokens/CostUSD/Context`.
  Claude отдаёт итог хода в `turn.ended.result`; OpenCode — дельту usage в
  `turn.ended.result`; Codex шлёт накопительные `usage`-события (total tokens, без
  cost) и `turnResult` без токенов; Native — `turn.ended.result` с суммой по шагам и
  `usage` с контекстом; `native_usage_daily` — только дневные агрегаты, **по шагам
  токенов нет ни у кого, кроме суммы хода**.
- `internal/adapters/http/diagnostics.go`, `web/src/components/diagnostics/*` — это
  диагностика производительности браузера/сервера, не инспектор траектории.
  `web/src/stores/session.ts`, `web/src/lib/events.ts` — складка событий в чат;
  `TurnOutline.tsx`/`turns.ts` — оглавление по пользовательским сообщениям;
  `DiffPanel.tsx` — changes. Trajectory и feedback в коде отсутствуют.

### UI-каркас и DESIGN.md

- `web/src/stores/layout.ts`: `Dock = 'terminal' | 'changes' | 'context' | null`,
  ширины доков в `localStorage`, `visibleDock`, `canOverlayChat` (Changes/Context
  оверлеят чат на 721–1100px), `Pane = 'overview' | 'issues' | 'sessions' | 'chat' |
  'requests' | 'changes' | 'context'` в `session.ts`. `App.tsx` рендерит доки и
  мобильные panes; `Shell.tsx` — `DockRail`, `PaneBar`; `ChatHeader.tsx` — мобильные
  кнопки Changes/деталей. Горячие клавиши single-key: `j/k, r, /, c, n, f, t, 1–3, d`.
- `DESIGN.md`: одна тёплая бумага `paper`, регионы разделены 1px `rule`, без теней/
  градиентов/блюра; системный sans для всего, PT Mono только код/пути/диффы; три
  сигнальных цвета (`act` только нажимаемое, `req` — требует владельца, `bad` —
  ошибка/разрушение); состояние формой квадратной метки, не цветом; радиусы 6px
  (12px композер), скругления-пилюли запрещены; подписи sentence case без
  uppercase/letter-spacing; motion короткий, с reduced-motion; `paper-2` не фон
  панели (только hover-строки и output-блоки); новые модалки — `<dialog>` на
  `paper` с 1px `rule-strong`, как существующие `fork-dialog`/`settings`.
- `docs/native-openchamber-parity.md`: feedback и trajectory в go-chamber не заявлены;
  файловый просмотр ограничен ссылками и Changes.

## Детальный дизайн

### 1. Файловый браузер и превью

#### 1.1. Безопасность путей и общие правила

- Корень — `snap.Cwd` сессии (для worktree это путь worktree, для чата без проекта —
  управляемая папка чата; если папки нет — ошибка `ErrFolderGone`/404 как в Changes).
- Все новые операции идут через новый адаптер `internal/adapters/fsys/workspace_browser.go`
  поверх `os.OpenRoot(root)`: `filepath.IsLocal`/slash-нормализация, `O_NONBLOCK` для
  файлов, `Stat` → только regular/dir, symlink-выход за root отклоняется самим
  `os.Root` (включая гонку подмены симлинка). Абсолютные пути из query не
  принимаются: только относительные slash-пути от корня (`""` = корень). `..`, NUL,
  `\`-разделители, попытка выйти за корень → 403.
- DTO и порт объявляются в `app` (потребитель): `WorkspaceBrowser` с методами
  `List(ctx, sessionID, rel, opts)`, `Open(ctx, sessionID, rel)` (возвращает
  `io.ReadCloser`, размер, mime/kind), `Resolve` для проверки; ошибки
  `ErrWorkspaceOutside`, `ErrWorkspaceNotFound`, `ErrWorkspaceNotDir`,
  `ErrWorkspaceNotRegular`, `ErrWorkspaceTooLarge`, `ErrWorkspaceUnsupported`.
  `SessionFiles.Resolve` для старых ссылок не ломаем; новые маршруты используют
  `WorkspaceBrowser`.
- Лимиты: список каталога — `limit` по умолчанию 500, максимум 2000 записей
  (`truncated: true`), сортировка: каталоги первыми, затем имя case-insensitive +
  natural/стабильно; по умолчанию скрываются имена на `.` (включая `.git`),
  переключатель `hidden=1` показывает; `kind: dir|file|other` (`other` — симлинк
  вне root, специальные файлы, нечитаемое — не кликабельно/скачивается как ошибка).
- Никакого кэша листинга v1 (файлы меняются агентом); обновление — кнопка Refresh и
  повторная загрузка при открытии панели/смене сессии. Ошибки чтения одной папки
  показываются строкой под уровнем, не ломая остальное дерево.
- Текст/код/Markdown/изображения по-прежнему читаются через существующий
  `GET /api/sessions/{id}/file` (он уже отдаёт `text/plain`, sandbox CSP, картинки
  inline; HTML/SVG/PDF там остаются download — регресс-тест сохраняем). `FileViewer`
  читает до `PREVIEW_LIMIT` = 512 KiB и показывает «Showing first … Download full».

#### 1.2. API-контракты

- `GET /api/sessions/{id}/files?path=<rel>&hidden=0|1&limit=<n>` →
  ```json
  {
    "path": "docs",
    "entries": [
      {"name": "img", "path": "docs/img", "kind": "dir"},
      {"name": "plan.md", "path": "docs/plan.md", "kind": "file",
       "size": 1234, "modifiedAt": "2026-12-17T10:00:00Z", "preview": "markdown"}
    ],
    "truncated": false
  }
  ```
  `preview` — подсказка классификатора (`markdown|code|image|pdf|html|office|binary`),
  вычисляется по расширению/имени (`lib/files.ts`-совместимо). 403 — вне корня,
  404 — нет сессии/пути, 422 — путь не каталог, 400 — плохие query. `Cache-Control:
  no-store`, `X-Content-Type-Options: nosniff`.
- `GET /api/sessions/{id}/preview?path=<rel>` — безопасный просмотр «активных»
  форматов:
  - `.html`/`.htm` (≤ 2 MiB): `Content-Type: text/html; charset=utf-8`,
    `Content-Disposition: inline`,
    `Content-Security-Policy: sandbox; default-src 'none'; style-src 'unsafe-inline';
    img-src data:; font-src data:; base-uri 'none'; form-action 'none'`,
    `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`. В UI — `<iframe
    sandbox="">` (без `allow-scripts`/`allow-same-origin`) на этот URL; скрипты,
    внешние ресурсы, формы, meta-refresh, вложенные фреймы и доступ к родителю
    заблокированы. Относительные локальные CSS/JS/картинки в v1 не подтягиваются —
    это осознанное ограничение; пользователь видит статический документ и может
    скачать файл.
  - `.pdf` (≤ 25 MiB): `application/pdf`, `Content-Disposition: inline`,
    `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`; отдаётся потоково
    через `os.Root` (без чтения всего файла в память).
  - Office (`doc/docx/xls/xlsx/ppt/pptx/odt/ods/odp`): по умолчанию через
    `OfficeDocuments.PDF` (раздел 2) → `application/pdf` inline. Если движок
    недоступен/упал — JSON-ошибка (`503` с `code: "office_unavailable"` или `422` с
    `code: "office_failed"`). Для workspace-файлов 6 форматов `office.Supports`
    поддерживается `?as=text`: сервер отдаёт `text/plain; charset=utf-8` с
    извлечённым `office.Extract` (≤ 512 KiB) и `X-Content-Type-Options: nosniff`;
    UI при ошибке рендера автоматически запрашивает этот текстовый fallback и
    помечает его «Rendered preview unavailable; showing text», а для legacy
    `.doc/.xls/.ppt` показывает «Download to open» + причину.
  - `?as=text` для не-Office файла → `415`; прочие расширения → `415`; UI их в
    `/preview` не зовёт.
- `GET /api/sessions/{id}/office/{document}/pdf` — для загруженных Office-оригиналов
  (`OfficeDir`), тот же рендер в PDF; `/text` и download остаются для fallback и
  совместимости. Проверка `ValidOfficeAttachmentID`, владения сессией и лимита
  10 MiB — как в `readOffice`.
- `GET /api/sessions/{id}/complete/files?q=…` уже существует — используем в панели
  Files как «Find file»: 80ms debounce, отмена `AbortController`, до 50 совпадений,
  клик открывает `FileViewer`.
- `GET /api/sessions/{id}/file` не меняет контракт и заголовки; HTML/SVG/PDF через
  него по-прежнему не рендерятся (тест `files_test.go` сохраняется).

#### 1.3. UI файлового браузера и превью

- Добавить dock-вкладку **Files** (`Dock = … | 'files' | 'trajectory'`):
  - `stores/layout.ts`: `tabs`, `validDock`, `readWidths`, `visibleDock`,
    `toggleDock`, `canOverlayChat` — `files` доступен при открытой сессии (включая
    чаты вне проекта; в отличие от Changes, не требует `hasProjectSession`),
    `trajectory` — для любой сессии; обе вкладки могут оверлеить чат в CROWDED;
    ширины доков сохраняются как у существующих. Single-key горячую клавишу не
    добавляем (не занимать занятые буквы; при желании позже — палитра/меню).
  - `Shell.tsx` `DockRail`: кнопка `Files` (lucide `FolderTree`/`Folder`),
    `Trajectory` (`ListTree`/`Activity`), подпись sentence case; `App.tsx` рендерит
    `FilesPanel`/`TrajectoryPanel` в `.dock-body` и в мобильных `.files-pane`/
    `.trajectory-pane`.
  - На телефоне: `Pane` += `files|trajectory`; в `ChatHeader` (детали сессии)
    кнопки `Files` и `Trajectory` рядом с `Changes`, как сейчас для Changes;
    `routeSync` уже трактует не-`chat` pane как overChat-шаг.
- `FilesPanel.tsx` (новый `components/files/`):
  - шапка: корень сессии (`PathText`), кнопка Refresh, поле Find file (существующий
    `completeFiles`), переключатель «Show hidden» (`aria-pressed`), ошибка/повтор;
  - дерево с поуровневым раскрытием: каждая папка грузит `/files?path=…`;
    состояния loading (скелет), empty, truncated («more entries not shown»),
    per-level ошибка; каталоги раскрываются/сворачиваются, файлы открывают
    `FileViewer` (переиспользуем существующий диалог и его `useBackStep`/фокус);
    текущий файл помечается `aria-current`;
  - клик по `other`/вне root — не открывает, показывает причину.
- `FileViewer`/`FileLink.tsx`:
  - расширить `fileKind`: `image | markdown | text | pdf | html | office | download`;
    добавить `previewUrl(sessionId, path)` и `officePdfUrl(sessionId, id)` в
    `lib/api.ts`/`inline-office-files.ts`;
  - для `html` — `<iframe className="file-viewer-frame" title={label}
    sandbox="" src={previewUrl(sessionId, path)} />`; для `pdf` и `office` —
    `<iframe className="file-viewer-frame" title={label} loading="lazy"
    src={previewUrl(sessionId, path)} />` (браузерный PDF-viewer; для вложения —
    `/office/{id}/pdf`), без `sandbox`-атрибута, потому что встроенному
    PDF-viewer нужны его внутренние скрипты; ответ при этом `nosniff`/inline/
    no-store, а скрипты PDF не имеют доступа к DOM приложения. При ошибке
    загрузки/`office_unavailable` — fallback-текст (для Office) или сообщение с
    кнопкой Download (для PDF). Проверить поведение PDF-iframe в Chrome/Safari/
    Firefox и на мобильном; если встроенный viewer где-то не открывается —
    оставляем fallback download, без добавления тяжёлого PDF.js (открытый вопрос).
  - Markdown в `FileViewer`: передавать базовую папку документа в `Markdown` через
    контекст (`MarkdownBase` рядом с `SessionFiles`); `MdImage` и
    `MdLink` резолвят относительный `src`/`href` от папки документа
    (`path.Join(dir, src)`), абсолютные/`file://` — как раньше, выход за корень
    отклонит сервер. Внешние URL по-прежнему не загружаются (`MdImage` даёт ссылку).
  - Кнопка Download остаётся на всех видах; для PDF/Office fallback тоже.
- CSS: плоские правила/tokens `index.css` (`--paper`, `--rule`, `--t-meta`,
  `--font-mono` только на путях); без новых цветов/теней; иконки lucide 14–16px;
  цели на телефоне ≥44px; reduced-motion наследуется.

### 2. Office render / convert / recalculate

#### 2.1. Выбор подхода

- **Выбрано: опциональный системный LibreOffice (`soffice` / `libreoffice`) как
  внешний процесс + существующий pure-Go `office/text.go` как fallback.**
  Обоснование: один Go-бинарник и офлайн-фронтенд сохраняются; рендер/конвертация
  Office с приемлемой точностью на чистом Go или через небольшой WASM-пакет
  недостижимы (LibreOffice WASM — десятки–сотни МиБ, требует JS/браузер или
  WASM-runtime, отдельный релизный цикл), а внешние инструменты уже являются
  нормой проекта (`git`, `gh`, `glab`, `tmux`, CLI-агенты). Движок не
  скачивается и не встраивается; при его отсутствии всё продолжает работать в
  текстовом/скачиваемом режиме.
- Обнаружение: `GO_CHAMBER_SOFFICE` (путь), иначе `exec.LookPath("soffice")` /
  `"libreoffice"`; версия — `soffice --version` (кэшируется на процесс), флаг
  `-soffice` не обязателен (можно добавить как явный override; документировать в
  `docs/native-runtime.md`).
- Движок не ищет другие установки и не ставит зависимости; при исчезновении/поломке
  после старта каждая операция честно возвращает `ErrOfficeUnavailable`.

#### 2.2. Операции и лимиты

| Операция | Вход | Выход | Кто использует |
|---|---|---|---|
| `RenderPDF` | doc/docx/xls/xlsx/ppt/pptx/odt/ods/odp, ≤ 10 MiB | PDF ≤ 50 MiB | UI-превью workspace-файла и Office-вложения |
| `Convert` | те же + формат | файл в `outputs/<session>/documents/` ≤ 50 MiB | Native `document_convert` |
| `Recalculate` | xls/xlsx/ods | xlsx/ods ≤ 50 MiB | Native `document_recalculate` (после проверки фикстурой) |
| `document_render` (PNG страниц) | — | — | **не делаем в v1**; UI-превью = `RenderPDF`, модель читает текст через `read` |

- Форматы `Convert` v1 (минимальный набор, фильтры LibreOffice проверить smoke-тестом):
  Word (doc/docx/odt) → `pdf`, `docx`, `odt`, `txt`; Excel (xls/xlsx/ods) → `pdf`,
  `xlsx`, `ods` (CSV не в v1: требует выбора листа/фильтра); PowerPoint
  (ppt/pptx/odp) → `pdf`, `pptx`, `odp`. Неподдерживаемая пара — `ErrOfficeUnsupported`
  до запуска процесса.
- Инвокация: `exec.CommandContext(ctx, soffice, "--headless", "--norestore",
  "--nolockcheck", "--nodefault", "--nofirststartwizard",
  "-env:UserInstallation=file://<tmp>/profile", "--convert-to", filter,
  "--outdir", <tmpout>, <abs input path>)`.
  Вход пишется в приватную временную папку `0700` с абсолютным путём (защита от
  имени, начинающегося с `-`, и от подмены); shell не используется; stdout/stderr
  ограниченно логируются (не отдаются клиенту сырыми). Новый пустой профиль на
  вызов исключает конфликты параллельных/зависших экземпляров и макросы из профиля
  пользователя; таймаут (60 с, контекст запроса тоже отменяет) убивает группу
  процессов (`Setpgid`/`Kill(-pid)` на Unix; на Windows — `Process.Kill`), ждёт
  выхода, удаляет временную папку и профиль.
- Глобальный семафор: 1–2 одновременных конвертации (настраиваемая константа, по
  умолчанию 1) + ограничение очереди/ожидания контекстом; отмена читателя снимает
  его запрос, общий in-flight запрос отменяется, когда ушёл последний читатель
  (singleflight).
- Валидация входа до LibreOffice: расширение из списка, размер ≤ 10 MiB, для
  OOXML/ODF — проверка ZIP-пакета (частей ≤ 4096, суммарный распакованный размер
  ≤ 256 MiB, без duplicate parts/external traversal — переиспользовать/расширить
  `office.open`), regular file. Валидация выхода: ровно один ожидаемый файл,
  regular, размер ≤ 50 MiB, не пустой, для PDF — сигнатура `%PDF-`.
- Кэш PDF-превью: `dataDir/office-cache/<sessionID>/<sha256>.pdf` (папка 0700,
  файл 0600, атомарная запись temp+rename). Ключ: SHA-256 исходных байт +
  расширение + операция/формат + `engineVersion` (смена версии LibreOffice
  инвалидирует). TTL 7 суток и общий лимит 256 MiB на диске (LRU-вытеснение по
  mtime при записи/старте; ошибки удаления логируются и повторяются позже).
  `SessionFiles.EraseSession` удаляет и `office-cache/<session>` (обновить тест).
  В памяти — только singleflight, без вечного кэша байт (или ограниченный LRU
  ≤ 64 MiB; достаточно singleflight + дисковый кэш).
- Артефакты конвертации/пересчёта: `dataDir/outputs/<sessionID>/documents/<base>-<random>.<ext>`
  (0700/0600), путь возвращается инструменту; файл читается существующим `read`
  (OutputDir уже в `ReadRoots`) и удаляется вместе с сессией. В рабочую папку
  инструменты не пишут.
- Fallback: `OfficeDocuments.PDF` при `ErrOfficeUnavailable` не кэширует ошибку;
  UI для 6 форматов `office.Supports` показывает текст, извлечённый существующим
  `office.Extract` (через `GET /api/sessions/{id}/preview?path=…&as=text`), с
  пометкой «Rendered preview unavailable; showing text».
  Для legacy `.doc/.xls/.ppt` — download. Ошибка самого движка на валидном файле —
  `office_failed` (422) с короткой причиной, без спама логами на каждый повтор.

#### 2.3. Слои и Native-инструменты

- `internal/app/office_documents.go`: use case `OfficeDocuments` + порт
  `OfficeEngine` (`Available`, `Version`, `RenderPDF`, `Convert`, `Recalculate`) и
  `OfficeCache`/`OfficeArtifacts` (put/get, save, delete session cache), ошибки
  `ErrOfficeUnavailable`, `ErrOfficeUnsupported`, `ErrOfficeInvalid`, `ErrOfficeTooLarge`,
  `ErrOfficeTimeout`, `ErrOfficeFailed`. Сервис проверяет сессию/размер/формат,
  вызывает движок, кладёт PDF в кэш и сохраняет артефакты; HTTP и Native не знают
  деталей `soffice`.
- `internal/adapters/office/render.go` (+ `testdata`, `render_test.go`): реализация
  движка (detect/version, temp dirs, семафор, таймаут, kill process group, проверка
  выхода). `internal/adapters/fsys/office_store.go` или `office/cache.go` — кэш и
  outputs.
- Native: `document_convert` и `document_recalculate` доступны только когда
  `OfficeDocuments.Available()`; определения и execute в `nativetools` (или
  обёртка в `adapters/native`, если PLAN1 уже дал реестр). Аргументы:
  `document_convert {path, format}`; `document_recalculate {path, format}` (xlsx|ods).
  Входной путь резолвится с той же read-авторизацией, что `read` (cwd + `ReadRoots`/
  Office-вложения); результат — текст `<Converted|Recalculated> <path> to <format>
  (<bytes>): <output path>` + подсказка скопировать/прочитать. Запись только в
  `outputs/<session>/documents/`. `NeedsApproval`: инструменты не меняют workspace,
  поэтому допустимы без отдельного подтверждения (но подчиняются существующим
  правилам allow/ask/deny и `read-only` не блокирует чтение; при желании владелец
  может добавить deny/ask на имя). `document_render` не регистрируем; если позже
  понадобится PNG-страниц — отдельный этап с Poppler/`pdftoppm`.
- Пересчёт формул: `soffice --convert-to xlsx/ods` с пустым профилем должен
  пересчитать формулы при загрузке; проверить фикстурой книги с заведомо устаревшим
  `<v>` (например `1+1` → `2`). Если в целевом LibreOffice это не гарантируется
  без настроек профиля — `document_recalculate` не выпускаем (остаётся только
  `RenderPDF`/`Convert`), зафиксировать в открытых вопросах.

### 3. Trajectory-инспектор

#### 3.1. Какие данные уже есть и чего не хватает

| Данные | Источник | Чего не хватает |
|---|---|---|
| Порядок событий | `events.seq` | достаточно |
| Время события | — | **нужен `Event.At`** (сейчас нет) |
| Границы хода | `turn.started` / `turn.ended` | `turn.started` без `TurnID`; у старых/импортированных сессий может не быть |
| Записи | `item.updated`: kind/status/name/input/text/path/diff/exitCode/parent/agentId; `text.delta` | старт/конец выводятся из первого/терминального события item; текст ассистента может быть только из дельт до финального update |
| Запросы | `request.opened/resolved` (OpenedAt, Answer) | время resolved только из `At` |
| Токены/стоимость | `turn.ended.result` (Claude/OpenCode/Native), `usage` (Codex totals, Native context) | по шагам/инструментам токенов нет; не выдумывать |
| Субагенты | `ItemSubagent.AgentID`, `subagent.spawned` | отдельный лог ребёнка; связь по agentId/item |
| Ошибки/стопы | `TurnResult.Error/IsError/Stopped/InterruptionReason`, `ItemError`, `ItemStatus failed/stopped` | достаточно |

- **Изменение домена**: в `domain.Event` добавить `At time.Time
  'json:"at,omitzero"'` (stdlib). `Hub.Publish` проставляет `At = time.Now().UTC()`,
  если он ещё не задан (тестам/импорту можно задать явно); присваивается до
  `log.Append`, поэтому timestamp попадает в `events.body` без миграции SQLite.
  Старые строки читаются с нулевым `At` — проекция помечает тайминги как
  недоступные (`null`), не подставляет время из `seq`. `Event.Valid` не меняется;
  JSON аддитивен; PLAN7 v1 экспортирует `at` как часть тела события, старые экспорты
  без `at` декодируются. TypeScript `SessionEvent` получает `at?: string` (чат его
  игнорирует).
- Одна миграция не нужна; если в будущем понадобится фильтр по времени, добавим
  колонку/индекс отдельно.

#### 3.2. Проекция и API

- Чистая функция в `internal/app/trajectory.go` (`projectTrajectory(events, opts)`)
  без I/O: fold событий в `TrajectoryTurn`/`TrajectoryRecord`.
  - **Turn**: границы между `turn.started` и `turn.ended`; номер — 1-based порядок
    `turn.started` в сессии. Если `turn.started` нет (старый импорт), группируем по
    `Item.TurnID`, а при отсутствии — одна синтетическая группа `number: 0` с
    пометкой; не падаем.
  - **Step**: явной сущности шага модели в событиях нет; условно группируем
    инструменты/команды после сообщения ассистента до следующего сообщения
    ассистента/конца хода (в DTO поле `step` — порядковый номер внутри turn, для
    отображения; без выдуманных таймингов). Если группировка неочевидна — запись
    остаётся на верхнем уровне turn.
  - **Record**:
    - item-записи: старт = `At` первого `item.updated` с этим ID, конец = `At`
      терминального `item.updated`; `durationMs = endedAt - startedAt`, только если
      оба времени есть и конец ≥ старт; иначе `null`.
    - для `assistant_message`/`reasoning`: `ttftMs = At(первого text.delta) -
      startedAt` (если оба есть); текст — из финального `item.updated`, иначе
      склейка дельт; `textTruncated`/`textBytes`.
    - `tool_call/command/file_change/subagent/plan/error/hook/decision`: name,
      input, output(text), exitCode, path, diff, parentId, agentId, status.
    - `request`: открытие/ожидание/ответ; `waitedMs = resolvedAt - openedAt`
      (resolvedAt из `At` события resolved, openedAt из `Request.OpenedAt` или `At`
      opened); открытый запрос — `waitedMs: null`, `state: pending`.
    - `usage`: отдельные служебные записи для `usage`-событий с полями
      input/output/total/cost/context и `reported: true|false`; для `turn.ended`
      токены/стоимость кладём в `turn.usage` (`source: "turn.result"`), для Codex —
      из последнего `usage` (`source: "usage"`, накопительные totals, не выдаём за
      дельту хода; если можно вычесть предыдущее usage в том же ходе — показываем
      оба числа честно с пометкой). Ноль (`0` при `costReports>0`/явном отчёте)
      отличается от отсутствия (`reported:false`/поле отсутствует).
  - Пагинация по ходам через read-пул SQLite (не блокирует writer):
    - расширяем PLAN7-порт `SessionLogPageReader` (или, если PLAN7 ещё не влит,
      добавляем тот же метод в `sqlite.eventLog`) методом `ReadEventsBefore(ctx,
      session, beforeSeq, limit)` — `SELECT body FROM events WHERE session_id=? AND
      seq<? ORDER BY seq DESC LIMIT ?` через `read`, с разворотом в возрастающий
      порядок; для trajectory также нужны границы ходов: запрос по частичному
      индексу `events_state` (`type='turn.started'`), без полного скана `events`.
    - `GET /api/sessions/{id}/trajectory?limit=<turns>&before=<seq>`: `limit` —
      число ходов, по умолчанию 5, 1..10; `before` — эксклюзивный курсор `seq`
      (начало самого старого уже отданного хода), отсутствует = хвост сессии.
      Ответ:
      ```json
      {
        "turns": [{
          "key": "turn-3", "number": 3,
          "startedAt": "…", "endedAt": "…", "durationMs": 1234,
          "status": "completed|failed|stopped|interrupted|running",
          "result": {"isError": false, "stopped": false, "error": "", "interruptionReason": ""},
          "usage": {"inputTokens": 120, "outputTokens": 45, "costUsd": 0.01,
                    "source": "turn.result", "reported": true},
          "records": [{
            "id": "item:it-…", "kind": "tool_call", "name": "Bash",
            "status": "completed", "parentId": "",
            "startedAt": "…", "endedAt": "…", "durationMs": 842,
            "input": "{\"command\":\"go test ./…\"}", "output": "ok",
            "outputTruncated": false, "exitCode": 0, "path": "", "diff": "",
            "ttftMs": null
          }],
          "truncated": false
        }],
        "before": 41, "hasMore": true, "lastSeq": 180
      }
      ```
      `key` — `Item.TurnID`/синтетический; `number` — номер хода (для старых
      неизвестен → `0`). События `session.state/title/quota/review.*/background.work/
      goal/queue/multi-run/removed` в записи не попадают (кроме использования
      `turn.started/ended`); `subagent.spawned` может дополнять `agentId`.
    - Лимиты страницы: не более 10 ходов, ≤ 4000 сырых событий и ≤ 2 MiB JSON
      на страницу (при превышении — `truncated:true` у хода/страницы и честная
      граница; лучше вернуть меньше ходов, чем обрезать без курсора). Текст
      записи обрезается до 32 KiB UTF-8 с `*Truncated` + `bytes`; полный текст
      остаётся в транскрипте/экспорте. `input`/`diff` тоже ограничены 32 KiB.
      `Cache-Control: no-store`; 404 — нет сессии; 400 — плохие параметры.
    - Live: при открытой панели перезапрашиваем хвост при смене статуса сессии
      (`running`→`idle/interrupted`, `chat.turnResults`) и по кнопке Refresh, не на
      каждый `text.delta`; текущий ход без `turn.ended` отдаётся как `running` с
      `endedAt:null`, `durationMs:null` (не выдумываем длительность; в шапке хода
      можно показать «running» и время начала).

#### 3.3. UI-представление по DESIGN.md

- Вкладка **Trajectory** в правом доке (как Changes/Context), на телефоне — pane
  через кнопку в `ChatHeader`; `TrajectoryPanel.tsx` + CSS.
- Плоский ledger на `paper`: шапка с числом ходов/инструментов, суммарными
  токенами/стоимостью (только если `reported`; иначе «not reported»/«—»), Refresh;
  сверху кнопка «Load older turns», если `hasMore` (курсор `before`, сохранение
  позиции скролла как в истории чата/`useReadingPlace`).
- Ходы — секции с 1px `rule`; заголовок: номер хода (как `.turn-no`, mono/ink-3),
  первая строка пользовательского сообщения (sans), статус словом/формой квадратной
  метки, длительность и токены/стоимость в `meta` (sans, tabular).
- Записи — строки: иконка lucide 13–16px, действие/имя (`Bash`/`read`/`Edit`),
  цель/путь/команда в PT Mono, краткий output-превью/итог, справа длительность
  (`meta`); failed — `bad` и `[exit N]` как в транскрипте; running — пунктирная
  линия/`[running]` без длительности; subagent — отступ/пунктирная рейка и ссылка
  на сессию ребёнка (существующая навигация). Записи `thinking/assistant` можно
  показывать компактно с Markdown-превью (только текст, `skipHtml`).
- Клик по строке раскрывает инспектор записи (аккордеон `<details>`/кнопка с
  `aria-expanded`): Timing (start/end/duration/TTFT/wait), Usage (если есть),
  Input и Output в `paper-2` output-блоках (max-height, scroll, `CopyButton`),
  path/diff; для request — kind/title/answer/wait. Никаких новых цветов/теней;
  моно только на коде/путях/командах; кнопки 28/30px (44px на телефоне);
  focus ring `act-ring`; motion/fade с reduced-motion.
- Состояния: загрузка — существующий `LoadingLine`/скелет; ошибка — `LoadFailed`
  с Retry; пустая сессия — «No activity yet»; старая сессия без `at` — в
  инспекторе «timing not recorded for this session» и `—`, без падений.
- Feedback-кнопок в Trajectory нет (как в DSH); они только в чате.

### 4. Feedback

#### 4.1. Модель и хранение

- Отдельная таблица SQLite (не события, не `native_conversations`), миграция
  `0053_feedback.sql`:
  ```sql
  CREATE TABLE feedback (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    target TEXT NOT NULL CHECK (target IN ('message', 'session')),
    item_id TEXT NOT NULL DEFAULT '',
    rating TEXT NOT NULL DEFAULT '' CHECK (rating IN ('', 'up', 'down')),
    note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (session_id, target, item_id),
    CHECK (
      (target = 'message' AND item_id <> '' AND rating IN ('up', 'down')) OR
      (target = 'session' AND item_id = '' AND rating IN ('', 'up', 'down'))
    )
  ) WITHOUT ROWID;
  ```
  Время — RFC3339Nano UTC (`formatTime`/`parseTime` как в `store.go`), `note` —
  пустая строка или непустой обрезанный текст. Одна актуальная запись на цель;
  повторный `PUT` перезаписывает (last-write-wins, single-user); `DELETE` удаляет;
  история правок не хранится. `ON DELETE CASCADE` + `foreign_keys=1` удаляет
  feedback при `EraseSession`/удалении сессии (добавить проверку в
  `EraserContract`/sqlite-тест). Форки и импортированные сессии feedback не
  наследуют. Feedback **не** пишется в `events`, `Conversation`, контекст модели,
  не вызывает ход и не участвует в компакции/форке/хендоффе.
- `internal/domain/feedback.go`: value objects `FeedbackTarget` (`message|session`),
  `FeedbackRating` (`up|down`), валидация rating/target; `app/feedback.go` —
  `Feedback` use case, лимит `feedback.MaxNoteBytes = 8 << 10` (8192 байт UTF-8;
  проверять `utf8.ValidString` и `len`), обрезка внешних пробелов, пустая заметка →
  отсутствие; `ErrFeedbackTarget`, `ErrFeedbackNoteTooLarge`, `ErrFeedbackInvalid`.
  Проверка цели сообщения: item существует и его последний `item.updated` имеет
  `kind=assistant_message` и `status=completed` (не streaming/pending; failed/
  stopped не оцениваем в v1). Для этого порт `FeedbackTargets`/`EventLog`
  (`LatestItem(ctx, session, itemID)` или существующий `HandoffItem`-подобный
  запрос по `events_updates`).
- `internal/adapters/sqlite/feedback.go`: `FeedbackRepo` (`List`, `Put`, `Delete`)
  через writer; чтение — read-пул; upsert `ON CONFLICT(session_id,target,item_id)
  DO UPDATE SET rating=excluded.rating, note=excluded.note, updated_at=excluded.updated_at`
  (created_at сохраняется при update); `Delete` идемпотентен. Контракт
  `FeedbackRepoContract` в `apptest`.

#### 4.2. API

- `GET /api/sessions/{id}/feedback` → 200:
  ```json
  {
    "messages": [
      {"itemId": "it-…", "rating": "down", "note": "missed edge case",
       "createdAt": "…", "updatedAt": "…"}
    ],
    "session": {"rating": "up", "note": "useful session",
                "createdAt": "…", "updatedAt": "…"}
  }
  ```
  `messages` — в порядке первого создания (`created_at, item_id`); `session`
  отсутствует/`null`, если записи нет; `Cache-Control: no-store`.
- `PUT /api/sessions/{id}/feedback/messages/{itemId}` body
  `{"rating":"up|down","note":"…"}` → 200 сохранённая запись; 400 — пустой/неверный
  rating (`code: "invalid_rating"`) или заметка > 8192 байт UTF-8
  (`code: "note_too_large"`); 404 — нет сессии/сообщения; 422 — сообщение не
  завершённый `assistant_message`.
- `DELETE /api/sessions/{id}/feedback/messages/{itemId}` → 204 (идемпотентно; 404
  только если нет сессии).
- `PUT /api/sessions/{id}/feedback` body `{"rating":"up|down|","note":"…"}` →
  200 запись сессии; допустим только комментарий без rating; если оба пусты — 400
  (или трактовать как удаление; лучше 400, для удаления есть DELETE). Лимит заметки
  тот же 8192 байт. `DELETE /api/sessions/{id}/feedback` → 204 идемпотентно.
- Аутентификация/CSRF — существующие (`auth` + `sameOrigin` для не-safe методов);
  тело декодируется общим `decode` (≤1 MiB).

#### 4.3. UI и экспорт

- `web/src/stores/feedback.ts` (zustand, по образцу `drafts.ts`/`answers.ts`):
  `bySession` с `messages`/`session`/`status`/`error`; `load(sessionId)` при
  открытии чата (или лениво при первом действии), `saveMessage`, `removeMessage`,
  `saveSession`, `removeSession`; ответ сервера — источник истины; ошибки
  пробрасываются в `notify`/`fail`; список обновляется при смене сессии.
- `Transcript.tsx` `AssistantMessage`: для `status==='completed'` и непустого
  текста (как `CopyButton`/`Save as note`) добавить пару ghost-icon кнопок
  `Like`/`Dislike` (`ThumbsUp`/`ThumbsDown` 14px, `aria-label` «Like answer»/
  «Dislike answer», `aria-pressed`). Активная оценка остаётся видимой без hover
  (filled ink, не синий — синий только нажимаемое); hover/focus показывает как
  существующие `.msg-actions`/`.msg-copy`, на touch — по тапу как
  `useTapActions`. Клик по уже активной оценке — retract (`DELETE`) без диалога;
  клик по другой/пустой — открывает `FeedbackDialog` с выбранной оценкой.
- `FeedbackDialog.tsx` (общий для сообщения и сессии, `<dialog>` на `paper`, как
  `ForkDialog`/`Settings`): заголовок «Feedback», выбранная оценка (для сессии
  необязательна), textarea «Comment (optional)» с лимитом/счётчиком, Save/Cancel;
  ошибка/превышение лимита — `role=alert` в диалоге, черновик сохраняется;
  успех закрывает диалог и показывает тихий notice. Заметка отображается в
  инспекторе/подсказке кнопки как обычный текст (не Markdown/HTML).
- `ChatHeader.tsx`: пункт «Feedback…» в меню «⋯» (и в мобильном sheet) открывает
  тот же диалог для сессии; после сохранения — видимый признак (например,
  `[feedback]`/иконка с `aria-label`) или только в меню; не занимать новый цвет.
- Экспорт (интеграция с PLAN7): `FeedbackReader` читает `List` для сессии; в
  `go-chamber-session/v1` заголовок JSONL получает необязательное аддитивное поле
  `feedback` (массив записей message/session, тем же JSON-форматом, что API);
  `transcript.md` получает секцию `## Feedback` в конце (оценка/заметка как
  текст/цитата); в ZIP достаточно `session.jsonl` + `transcript.md` (отдельный
  `feedback.json` не обязателен). Старые читатели v1 игнорируют необязательное
  поле; версия формата не меняется. Если PLAN7 ещё не реализован в момент
  реализации PLAN8, контракт фиксируется в `app/feedback.go`/тестах, а проводка в
  экспорт делается вместе с PLAN7.

## Изменения по слоям, порты и миграции

| Слой / файл | Что меняется |
|---|---|
| `internal/domain/event.go` | `Event.At time.Time 'json:"at,omitzero"'`; тест JSON roundtrip/omitzero. |
| `internal/domain/feedback.go` (новый) | `FeedbackTarget`, `FeedbackRating`, проверки; лимит заметки в app. |
| `internal/adapters/hub/hub.go` | В `Publish` проставлять `At` (UTC) до `Append`, если пуст; тесты hub/log. |
| `internal/app/workspace_browser.go` (новый) | Use case листинга/открытия/классификации файлов, лимиты, ошибки, порт `WorkspaceFS`. |
| `internal/app/office_documents.go` (новый) | `OfficeDocuments`, порты `OfficeEngine`/`OfficeStore`, форматы/лимиты/ошибки, кэш-политика. |
| `internal/app/trajectory.go` (новый) | Проекция `projectTrajectory`, DTO, пагинация, ошибки, порт `TrajectoryReader` (`ReadEventsBefore`/границы ходов). |
| `internal/app/feedback.go` (новый) | `Feedback` use case, валидация, порты `FeedbackRepo`/`FeedbackTargets`. |
| `internal/app/ports.go` | При необходимости расширить `SessionLogPageReader` (PLAN7) методом `ReadEventsBefore`; добавить узкие порты выше. |
| `internal/adapters/fsys/workspace_browser.go` (новый) | Реализация `WorkspaceFS` через `os.OpenRoot`: список одного уровня, hidden/limit/sort, safe open, regular/size/context, mime/kind. |
| `internal/adapters/fsys/session_files.go` | `EraseSession` удаляет `office-cache/<session>`; тест. |
| `internal/adapters/office/render.go` (новый) | Движок `soffice`: detect/version, temp dirs/profile, семафор, таймаут/kill, validate input/output, convert/render/recalculate. |
| `internal/adapters/office/cache.go` или `fsys/office_store.go` (новый) | Кэш PDF (sha256+version, TTL/LRU, 0700/0600, atomic) и сохранение артефактов в `outputs/<session>/documents/`. |
| `internal/adapters/office/text.go` | Не менять поведение; при желании вынести проверку ZIP-лимитов в общий helper для renderer. |
| `internal/adapters/sqlite/migrations/0053_feedback.sql` (новый) | Таблица `feedback` + CHECK/FK. |
| `internal/adapters/sqlite/feedback.go` (новый) | `FeedbackRepo` (List/Put/Delete, read-пул, upsert), тесты/контракт. |
| `internal/adapters/sqlite/events.go` (+ `history_page.go`) | `ReadEventsBefore`/чтение границ ходов через read-пул и `events_state`; `FeedbackTargets` latest item запрос; `EraseSession`/каскад. |
| `internal/adapters/http/server.go` | `Config`: `Workspace`, `Office`, `Trajectory`, `Feedback`; регистрация новых маршрутов. |
| `internal/adapters/http/files.go` (+ `preview.go`) | `GET /files`, `GET /preview` (html/pdf/office/text-fallback), сохранение старого `/file`. |
| `internal/adapters/http/office.go` | `GET /office/{document}/pdf`; ошибки `office_unavailable/failed`; старые `/text`/download без изменений. |
| `internal/adapters/http/trajectory.go` (новый) | `GET /api/sessions/{id}/trajectory` (limit/before, 404/400, no-store). |
| `internal/adapters/http/feedback.go` (новый) | GET/PUT/DELETE message/session feedback, коды ошибок, `Cache-Control: no-store`. |
| `internal/adapters/nativetools/tools.go` (+ `tools_test.go`) | Опциональные `document_convert`/`document_recalculate` при доступном движке; read-авторизация входа, вывод в outputs, `NeedsApproval` allow-list; `document_render` нет. |
| `cmd/go-chamber/main.go` | Сборка `WorkspaceBrowser`, `OfficeDocuments` (soffice detect/env, cacheDir, outputs), `Trajectory`, `Feedback`; передача в HTTP/`nativetools`; `SessionFiles` уже чистит outputs. |
| `web/src/lib/api.ts`, `files.ts`, `inline-office-files.ts` | Типы/URL `/files`, `/preview`, `/office/{id}/pdf`, trajectory, feedback; `fileKind` += pdf/html/office; base-dir для Markdown; `previewUrl`. |
| `web/src/components/markdown/FileLink.tsx`, `Markdown.tsx`, `MdImage.tsx` | `FileViewer` виды pdf/html/office/fallback; iframe sandbox; относительные ссылки/картинки Markdown; `MarkdownBase` context. |
| `web/src/components/files/FilesPanel.tsx/.css` (новый) | Дерево, refresh, hidden, find-file через `completeFiles`, открытие `FileViewer`. |
| `web/src/components/trajectory/TrajectoryPanel.tsx/.css` (новый) | Ledger/инспектор, пагинация, live-refresh, пустые/ошибочные состояния. |
| `web/src/components/feedback/FeedbackDialog.tsx` (новый), `stores/feedback.ts` (новый) | Диалог оценки/комментария, store сессии. |
| `web/src/stores/layout.ts`, `session.ts`, `App.tsx`, `Shell.tsx`, `ChatHeader.tsx`, `Transcript.tsx` | Dock tabs `files`/`trajectory`, Pane, rail/panes, мобильные кнопки, Like/Dislike в `AssistantMessage`, Feedback в меню шапки. |
| `docs/native-runtime.md`, `docs/native-openchamber-parity.md` | Описание файлового браузера/превью, optional soffice,feedback/trajectory и границ (после реализации). |

Миграции SQLite: **одна** — `0053_feedback.sql`. Timestamp `Event.At` живёт в
`events.body`, схема `events` не меняется. Новых таблиц для trajectory нет.
`EraseSession`/каскады и контрактные тесты обновляются.

## Этапы реализации

Каждый этап начинается с падающего теста; критерий готовности — зелёные целевые
Go/Vitest/Playwright тесты, `go test -race` для затронутых пакетов, отсутствие
регрессий существующих тестов и сохранение покрытия `web/src/lib`/`src/stores`
≥ 80% строк и ветвей.

### Этап 1. Файловый браузер и безопасные превью (без Office-движка)

- Тесты: `app/workspace_browser_test.go` (пути/симлинки/лимиты/сортировка/kind),
  `fsys/workspace_browser_test.go` (os.Root, FIFO/regular, hidden/truncated,
  отмена), `http/files_test.go` + `preview_test.go` (листинг, 403/404/422,
  HTML CSP/заголовки, PDF inline, `/file` без регрессий), Vitest `files.test.ts`/
  `FileLink`/`FilesPanel`/`Markdown` (base-dir, pdf/html iframe), Playwright
  `files-browser.spec.ts` (md/код/картинка/HTML/PDF, мобильный диалог, ошибка
  outside/secret). Реализовать `WorkspaceBrowser`, `/files`, `/preview`,
  `FilesPanel`, расширение `FileViewer`/`fileKind`/MarkdownBase, dock-вкладку и
  мобильный pane Files.
- Готово: дерево листает папки по одному уровню без выхода за корень; Markdown/
  код/изображения/PDF/HTML открываются из дерева и из ссылок; старый `/file`
  сохраняет HTML/SVG как download; e2e `files.spec.ts` зелёный.

### Этап 2. Office render/convert/recalculate

- Тесты: `app/office_documents_test.go` (кэш-ключ/version, singleflight, лимиты,
  unavailable, отмена, outputs только в dataDir, очистка при EraseSession),
  `adapters/office/render_test.go` с фейковым `soffice`-исполняемым файлом
  (аргументы без shell, temp/profile, timeout/kill, ненулевой exit, кривой выход,
  zip-бомба/лимиты) + опциональный smoke с реальным `soffice`, `http/office_test.go`
  (`/pdf`, fallback text, коды ошибок), `nativetools` тесты `document_convert`/
  `document_recalculate` (если включены; схема, read-roots, unavailable, вывод),
  фикстура книги с устаревшим `<v>` для recalc; Playwright `office-preview.spec.ts`
  с fake-soffice в PATH/`GO_CHAMBER_SOFFICE` и fallback-сценарий (реальные
  `native-office-files.spec.ts` остаются зелёными). Реализовать движок, кэш,
  `OfficeDocuments`, `/preview` Office, `/office/{id}/pdf`, fallback, Native tools,
  wiring.
- Готово: при наличии `soffice` Word/Excel/PowerPoint/ODF дают PDF-превью и
  конвертацию; при отсутствии — текстовый/скачиваемый fallback без ошибок 500;
  входные/выходные лимиты, таймауты и кэш проверены тестами; recalc либо проходит
  фикстуру, либо явно не включён.

### Этап 3. Trajectory-инспектор

- Тесты: `domain/event_test.go` (`At`), `hub` (At проставляется до персиста,
  повторный Publish/legacy), `app/trajectory_test.go` (группировка turn/step/tool,
  duration/TTFT/wait, failed/stopped/running, usage provenance, отсутствие `at`,
  fallback без `turn.started`, лимиты/truncation, пагинация), sqlite
  `ReadEventsBefore`/границы через `events_state` (read-пул, append во время
  чтения, `EraseSession`), HTTP `trajectory_test.go` (параметры/404/400/курсор),
  Vitest `TrajectoryPanel.test.tsx`/`api`/store (ходы, инспектор, load older,
  live, ошибки), Playwright `trajectory.spec.ts` (сессия fakeclaude/native с
  инструментами: открыть док, проверить записи, длительность/токены, раскрыть
  input/output, мобильный pane). Реализовать `Event.At`, порт чтения, проекцию,
  API, панель, dock/pane.
- Готово: журнал показывает ходы и записи без выдуманных таймингов/токенов,
  старые сессии открываются с `—`, пагинация не блокирует writer, live-хвост
  обновляется по завершении хода.

### Этап 4. Feedback

- Тесты: `domain/feedback_test.go`, `app/feedback_test.go` (валидация rating/note
  байт/пустой заметки, цель только completed assistant, idempotent delete,
  ошибки), sqlite миграция 0053 (свежая и апгрейд с 0052, FK cascade/EraseSession),
  `FeedbackRepo` contract, HTTP `feedback_test.go` (все методы/коды, same-origin,
  note > 8 KiB), Vitest `stores/feedback.test.ts`/`FeedbackDialog`/`Transcript`
  (Like/Dislike, retract, комментарий, ошибка, сессия), Playwright
  `feedback.spec.ts` (поставить Like + комментарий, перезагрузить, проверить,
  retract; session feedback; мобильный диалог). Проверка, что следующий запрос
  к модели/`Conversation` не содержит feedback. Реализовать таблицу/репозиторий/
  сервис/HTTP/store/UI.
- Готово: оценки/комментарии сохраняются и переживают restart, удаление сессии
  чистит feedback, в контекст модели не попадают; UI следует DESIGN (плоские
  ghost-кнопки, диалог на paper).

### Этап 5. Экспорт, совместимость, документация, полный прогон

- Интеграция с PLAN7: `FeedbackReader` в экспорте (аддитивное поле заголовка JSONL
  и секция Markdown), trajectory читает тот же reader; тесты экспорта с feedback и
  старым событием без `at`; обновление `docs/native-runtime.md` и parity-таблицы.
- Проверка миграции на копии реальной БД (0052 → 0053), больших сессий/каталогов,
  `make check` (Go race/покрытие, линтеры, `tsc -b`, Playwright), ручной smoke
  реального `soffice` (если установлен) и отсутствия `soffice`; выпуск фикстур
  документов/HTML/PDF.
- Готово: все этапы 1–4 зелёные, e2e-сценарий на каждую пользовательскую фичу,
  покрытие web-порогов сохранено, старые API/сессии/e2e не деградировали.

## TDD-план по видам тестов

- **Unit (Go)**:
  - `domain`: `Event.At` JSON/omitzero, feedback value objects;
  - `app`: `WorkspaceBrowser` (нормализация, ошибки, лимиты), `OfficeDocuments`
    (кэш/лимиты/ошибки/state transitions), `projectTrajectory` (все виды записей,
    тайминги, usage, отсутствие timestamp, fallback, truncation, пагинация),
    `Feedback` (валидация, цель, 8192 байта UTF-8, пустая заметка, удаление);
  - `adapters/office`: renderer с фейковым soffice (аргументы, temp/profile, timeout,
    kill, invalid output, размеры, zip-бомба), существующие `text_test.go` без
    изменений;
  - `adapters/fsys`: `WorkspaceFS` (os.Root, symlink escape, special files, hidden,
    truncated, cancel), `SessionFiles.EraseSession` с office-cache.
- **Race (`go test -race`)**:
  - `hub.Publish` с At и параллельными подписчиками;
  - `WorkspaceBrowser` параллельные листинги/открытия и отмена;
  - `OfficeDocuments` одновременные запросы одного/разных файлов (singleflight,
    семафор, отмена одного читателя);
  - `Feedback` параллельные PUT/DELETE по одной/разным целям, `Trajectory` чтение
    во время `Append` (read-пул не блокируется);
  - sqlite `Append` + `ReadEventsBefore` + `EraseSession`.
- **Contract (`internal/app/apptest`)**:
  - `EventLogContract`: round-trip события с `At`; legacy событие без `At`
    читается; `HistoryPage` не ломается;
  - новый `FeedbackRepoContract`: List/Put/Delete, upsert сохраняет `createdAt`,
    порядок, идемпотентный delete, удаление сессии;
  - `SessionRepoContract`/`EraserContract` — без регрессий, каскад feedback.
- **SQLite**:
  - `TestMigrationsAreNumberedInSequence` (0053), миграционный тест свежей БД и
    апгрейда с 0052 с существующими событиями/сессиями, FK-каскад feedback;
  - `ReadEventsBefore`/границы ходов: порядок, before/limit, read-пул, отмена,
    `EXPLAIN QUERY PLAN` использует PK/`events_state` без полного скана;
  - кэш/лимиты/удаление файлов (fsys).
- **HTTP**:
  - `files_test.go`/`preview_test.go`: `/files` (hidden/limit/truncated/errors,
    symlink outside), `/preview` (HTML CSP и точные заголовки, PDF streaming,
    Office unavailable/failed/fallback, 415, 404, 400), `/file` регресс;
  - `office_test.go`: `/office/{id}/pdf` (успех/404/вне сессии/unavailable),
    `/text` и download не сломаны;
  - `trajectory_test.go`: limit/before, 404/400, `Cache-Control: no-store`, JSON
    форма с null-таймингами, отмена;
  - `feedback_test.go`: GET/PUT/DELETE message/session, 400/404/422, note >
    8192, same-origin/без токена, пустая сессия/сообщение;
  - существующие `history_page_test.go`, `sessions_test.go`, `ws_test.go` —
    зелёные.
- **Native**:
  - `nativetools/tools_test.go`: `document_convert`/`document_recalculate` не
    зарегистрированы без движка; с фейковым движком — аргументы, неизвестный
    формат, unavailable, путь вне root, вывод в `outputs/<session>/documents`
    читается `read`; `NeedsApproval`; `cmd/go-chamber/native_test.go` — сквозной
    вызов через fake OpenAI-провайдер (как существующие native-тесты).
- **E2E/Playwright** (fakeclaude/fakecodex/native-provider; для Office —
  fake-soffice в `e2e/fixtures/office` или env `GO_CHAMBER_SOFFICE` без реальной
  траты ресурсов):
  - `files-browser.spec.ts`: дерево, secret/outside, md с относительной
    картинкой, code, png, pdf, html (скрипт не выполнения — проверить marker в
    родителе/iframe), мобильный fullscreen viewer;
  - `office-preview.spec.ts`: Office-оригинал и workspace-файл → PDF-превью,
    fallback при отключённом движке, download;
  - `trajectory.spec.ts`: ходы/записи/тайминги/токены, инспектор input/output,
    load older, live-обновление, мобильный pane;
  - `feedback.spec.ts`: Like/Dislike, комментарий, reload, retract, ошибки,
    session feedback, мобильный диалог;
  - существующие `files.spec.ts`, `native-office-files.spec.ts`, `design-rules.spec.ts`
    и весь набор — без регрессий.
- **Vitest**: `lib/files.test.ts` (kind/urls/relative/base), `lib/api` (новые
  методы/ошибки), `stores/layout` (новые dock/pane/visibleDock/widths),
  `stores/feedback`, `components/files/FilesPanel`, `components/markdown/FileLink`
  (pdf/html/office/fallback), `components/trajectory/TrajectoryPanel`,
  `components/feedback/FeedbackDialog`, `Transcript`/`ChatHeader` (Like/Dislike,
  меню), `App`/`Shell` (rail/panes); покрытие `src/lib`/`src/stores` ≥ 80%.
- **Фикстуры документов**: helpers для минимальных OOXML/ODF уже есть в
  `office/text_test.go`; добавить тестовые `.xlsx` с формулой (устаревший cached
  value), `.docx`/`.pptx` с кириллицей, минимальный валидный PDF (или сгенерировать
  в тесте), HTML с `<script>`/внешним `<img>`/`<base>`, Markdown с относительной
  картинкой и `../` попыткой, PNG/WebP; текстовые/бинарные файлы; большие файлы для
  лимитов; фейковый `soffice`-скрипт.

## Риски, edge cases и обратная совместимость

### Производительность и размеры

- Листинг каталога с десятками тысяч записей: читать не больше `limit+1` через
  `ReadDir`, не рекурсировать, не кэшировать; `truncated:true`; не блокировать
  UI-поток — запросы отменяемы.
- Большие файлы: `/file` и сейчас отдаёт файл целиком при download; превью читает
  ≤ 512 KiB (текст), HTML ≤ 2 MiB, PDF ≤ 25 MiB, Office ≤ 10 MiB; при превышении —
  явная ошибка/offer download, не обрезанный тихий просмотр. PDF-iframe не должен
  грузить весь файл в JS-память приложения.
- LibreOffice: запуск 1–2 с на документ, RSS сотни МиБ; семафор 1–2, таймаут 60 с,
  кэш PDF уменьшает повторы; очередь не бесконечна (ожидание ограничено ctx/таймаутом);
  кэш на диске ограничен 256 MiB/TTL 7 суток; ошибки удаления не ломают запрос.
- Trajectory: длинные сессии — пагинация по ходам, сырой поток не отдаём (только
  проекцию), страница ≤ 2 MiB/≤ 4000 событий, текст ≤ 32 KiB, чтение через read-пул;
  live-перезапрос только по завершении хода/статусу, не на каждый delta; DOM
  ограничен страницей (5–10 ходов), «Load older» дополняет.
- Feedback: одна строка на цель, запросы по PK; список маленький; экспорт читает
  таблицу без сканирования событий.

### Безопасность

- Пути файлов: `os.OpenRoot` + `filepath.IsLocal`/slash-нормализация; отказ от
  абсолютных путей в новых endpoint; symlink-escape и TOCTOU закрыты root-хендлом;
  special files отклоняются `Stat().Mode().IsRegular()`/`O_NONBLOCK`; ошибки не
  раскрывают пути вне сессии.
- HTML: untrusted-документ никогда не вставляется в DOM приложения; только
  `<iframe sandbox="">` + CSP `sandbox; default-src 'none'; style-src
  'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action
  'none'`. Скрипты, внешние сети, формы, meta-refresh, вложенные фреймы и доступ к
  родителю заблокированы. SVG остаётся download-only (не открываем как документ).
- PDF: браузерный/системный PDF-viewer парсит недоверенный файл; JS в PDF не
  исполняется нашим UI; PDF отдаётся same-origin с `nosniff`/`inline`/`no-store`,
  без `allow-same-origin`-мостов; если браузерный viewer нестабилен — fallback
  download, не встраивать сторонний JS без отдельного решения.
- Office: LibreOffice обрабатывает недоверенный документ с правами пользователя
  (как и CLI-агенты); это осознанный риск. Смягчение: лимиты входа (10 MiB,
  ZIP-проверка ≤ 256 MiB распакованных/≤ 4096 частей), пустой временный профиль
  (макросы пользователя не подхватываются), `--headless --norestore --nodefault`,
  без shell-инъекций (argv, абсолютный путь), таймаут/kill process group,
  concurrency-лимит, вывод только в app-owned каталоги, кэш 0700/0600 и удаление с
  сессией. Сетевые ссылки внутри Office не загружаем намеренно; проверить smoke.
- Trajectory: tool input/output — untrusted текст; рендерить как текст/`pre`/
  Markdown с `skipHtml`, не как HTML; ссылки только безопасные; данные не выходят
  за пределы сессии/авторизации. Feedback note — plain text, экранируется React;
  никакого Markdown/HTML; проверка размера UTF-8 байт до записи.
- Кэш Office: PDF содержит содержимое документа; ключ включает sessionID и
  sha256, папка только для этой сессии, не отдаётся чужим сессиям, удаляется при
  `EraseSession`; `Cache-Control: no-store` на превью.

### Edge cases

- Файлы: пустой каталог; каталог только со скрытыми файлами; очень длинные имена/
  Unicode; файл удалён/переименован между listing и открытием (404 с понятным
  текстом); файл изменён во время чтения (лимит/обрыв); бинарный файл с NUL/не
  UTF-8; файл без расширения/неизвестное расширение; симлинк на файл внутри root
  (разрешаем) и наружу (отклоняем/`other`); корень — `/` (не даём выйти выше);
  worktree удалён (`FolderGone`); сессия-чат с управляемой папкой; относительные
  ссылки Markdown с `..`/`./`/URL-кодированием; HTML с `srcdoc`/meta refresh/
  data-URL; PDF с нулевой длиной/битым файлом; Office с паролем/повреждённый/
  legacy без soffice; Office с именем `-foo.docx`; несколько одновременных
  превью одного файла; отмена запроса клиентом во время конвертации.
- Office: `soffice` отсутствует/версия не поддерживает фильтр/завис — fallback или
  `office_failed`; разные версии LibreOffice дают разный PDF — ключ кэша врёт?
  ключ включает версию движка; `/tmp` занят/нет места; output > 50 MiB; несколько
  файлов в `--outdir` (ожидаем ровно один, иначе `office_failed`); LibreOffice
  оставляет lock-файлы в temp — удаляем весь temp; Windows kill/профиль — проверить
  на целевых ОС (см. открытые вопросы).
- Trajectory: старая сессия без `At` → `null`/`—`, без `turn.started` → синтетический
  ход; импортированная история (события могли быть синтезированы) без таймингов;
  ход без `turn.ended` (running/interrupted); item без финального обновления
  (stopped/failed) — закрываем по `LeftByTurn`/последнему статусу; `At` идёт
  назад при смене часов — отрицательную длительность не показываем (`null`);
  текст только в дельтах; огромный tool output/input; субагент без сессии-ребёнка;
  несколько usage-событий в ходе (Codex totals, Native context) — не суммировать
  повторно; отчёт `0` vs отсутствие; запрос, открытый в одном ходе и закрытый в
  другом (waiting привязан к opened); удаление сессии во время чтения — fail-loud.
- Feedback: заметка ровно 8192 байта (граница), многобайтовый UTF-8 на границе,
  пробельная заметка, повторный PUT/быстрый двойной клик (single-user last-write
  wins, без дублей), retract отсутствующей записи (204), удаление сессии/сообщения
  (сессия каскадом; сообщение обновится/станет недоступным — PUT вернёт 404/422),
  streaming/failed/stopped сообщение не оценивается, fork/export: feedback не
  наследуется форком, но попадает в экспорт своей сессии; вторая вкладка не видит
  изменения до reload/повторного открытия (v1-ограничение, без push).

### Обратная совместимость

- `GET /api/sessions/{id}/file`, `POST/GET /office`, существующие форматы,
  `office.Supports` (6 форматов) и `office.Extract` не меняются; старые тесты
  `files_test.go`/`office_test.go`/`native-office-files.spec.ts` проходят.
- Новые поля/маршруты аддитивны; новый `Dock`/`Pane` значения старый
  `localStorage`-загрузчик отбрасывает/игнорирует; новые вкладки не обязательны
  для старых сессий.
- `Event.At` — необязательное JSON-поле; старые строки БД и экспорты без него
  читаются; миграция 0053 только добавляет таблицу; `EraseSession`/контракты
  обновляются без изменения существующих колонок.
- Формат лога v1 (PLAN7) не ломается: `at` — часть тела события, `feedback` —
  необязательное аддитивное поле заголовка/Markdown-секция; экспорт без feedback
  остаётся валидным.
- Поведение агентов/промптов не меняется, кроме появления двух Native-инструментов
  при наличии `soffice` (их можно не регистрировать без движка; при отключённом
  движке набор инструментов прежний).

## Открытые вопросы

1. **LibreOffice как внешняя зависимость**: устраивает ли владельца опциональный
   системный `soffice` (без WASM/скачивания) и какой приоритет у legacy
   `.doc/.xls/.ppt`? Если внешняя зависимость нежелательна — Office-превью
   останется только текстовым (как сейчас), без рендера/конвертации.
2. **PDF-превью**: достаточно ли браузерного PDF-viewer в `<iframe>` (с fallback
   download) на целевых браузерах/телефонах, или нужен lazy `pdfjs-dist` (новая
   зависимость, вес бандла)?
3. **Native-инструменты Office**: включать ли `document_convert`/
   `document_recalculate` в v1 (после проверки recalc) или ограничиться UI-превью
   и добавить инструменты отдельным этапом? Нужен ли `document_render` PNG-страниц
   при наличии Poppler?
4. **Feedback**: нужны ли категории (таксономия DSH) кроме Like/Dislike + заметки,
   нужна ли оценка Like/Dislike для сессии или только комментарий, и нужна ли
   история правок/optimistic concurrency между вкладками?
5. **Экспорт feedback**: подтвердить аддитивное поле `feedback` в заголовке JSONL
   v1 + секцию `## Feedback` в `transcript.md` (против отдельного `feedback.json`).
6. **Trajectory**: достаточно ли токенов/стоимости на уровне хода (по шагам
   провайдеры их не сообщают), нужна ли временная шкала/waterfall и виртуализация
   в v1, и как показывать сессии без `turn.started`/без `At`?
7. **Файловый браузер**: нужен ли поиск по содержимому/имени по всему workspace
   (кроме `@`-поиска по имени), live-watch каталогов, открытие в системном
   приложении, редактирование — всё это сознательно вне v1; подтвердить.

## Зависимости и оценка сложности

- **PLAN7** (мягко-обязательна для trajectory): `SessionLogPageReader.ReadEvents`/
  `ReadEventsBefore`, read-пул, формат v1 и экспорт; без PLAN7 trajectory можно
  сделать на том же sqlite-методе, но экспорт feedback/v1 согласуется с PLAN7.
- **PLAN1** (опционально): регистрация `document_convert`/`document_recalculate` в
  реестре инструментов вместо захардкоженного `nativetools`; без неё работают в
  текущем `nativetools`.
- **PLAN2** (не требуется): `document_render` PNG-страниц и `read_image` — вне v1.
- Внешняя среда: `soffice`/`libreoffice` — опционально; без него функции работают
  в fallback-режиме. Новых Go-зависимостей и npm-зависимостей в v1 не требуется
  (PDF через браузерный viewer; Shiki/react-markdown/lucide уже есть).
- Оценка сложности всего пункта: **L** (P2, четыре независимых блока):
  - файловый браузер и превью: **M** (новый безопасный листинг/превью, виды
    FileViewer, dock/pane, HTML/PDF sandbox, Markdown base-dir);
  - Office render/convert/recalculate: **M/L** (внешний процесс, кэш, лимиты,
    fallback, Native tools, recalc-проверка);
  - trajectory: **M** (timestamp событий, проекция с таймингами/usage, пагинация
    по ходам, UI-ledger);
  - feedback: **S/M** (таблица/репозиторий, API, диалог/store, экспорт-хук).
- Основные риски трудоёмкости: корректный kill/таймауты LibreOffice и кэш;
  безопасный HTML/PDF-просмотр в разных браузерах; пагинация trajectory без
  разрыва ходов и без блокировки writer; аккуратность интеграции feedback с
  PLAN7-экспортом.

## Краткое резюме

- Файловый браузер: dock-вкладка Files с поуровневым деревом через новый
  `WorkspaceBrowser` поверх `os.OpenRoot`; превью в существующем `FileViewer`,
  расширенном Markdown/кодом/изображениями/PDF/HTML/Office; старый `/file`
  сохраняет контракт и sandbox.
- Office: опциональный системный LibreOffice (`GO_CHAMBER_SOFFICE`/PATH) +
  существующий pure-Go текст как fallback; `RenderPDF` для превью, `Convert`/
  `Recalculate` для Native (после фикстуры), кэш PDF с TTL/LRU, без WASM и
  `document_render` PNG в v1.
- Trajectory: добавить `Event.At` в `Hub.Publish`, читать события страницами по
  ходам через read-пул, проецировать turn/step/записи с честными таймингами и
  токенами (где сообщены), показывать в правом доке/мобильном pane без выдуманных
  длительностей.
- Feedback: отдельная таблица `feedback` (миграция 0053) с Like/Dislike + заметкой
  к завершённому ответу и сессии, API GET/PUT/DELETE, диалог и ghost-кнопки в чате,
  экспорт через PLAN7; в события/контекст модели не попадает.
- Всё покрывается unit/race/contract/sqlite/http/Vitest/Playwright и фикстурами
  документов; миграция одна (`0053_feedback.sql`), остальные изменения API/лога
  аддитивны; основные риски — внешний LibreOffice (таймауты/кэш), безопасность
  HTML/PDF и производительность больших сессий.
