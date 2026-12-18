# PLAN11 — Ключевые фичи OpenChamber (Safety Net, Dev Preview, Agent Pages, MCP OAuth & Skills UI)

Связь с [PLAN.md](PLAN.md): пункт 11 макроплана (Волна 2, приоритет **P1**).
Опирается на завершённую Волну 1 (`ToolRegistry`, `HookRunner`, `NativePermissionRules`,
`WorkspaceBrowser`/`preview`, `mcpclient`, `NativeSkills`) и закрывает наиболее ценные
продуктовые разрывы с **OpenChamber**, органично ложащиеся в архитектуру локального
однопользовательского веб-кокпита в одном Go-бинарнике.

## Цель и границы

Добавить 4 независимых блока, которые можно поставлять отдельными PR:

1. **Safety Net и шаблоны Bash-разрешений** — промежуточный режим разрешений для Native
   между `auto` и `full-access`, плюс glob/prefix-шаблоны для команды `bash` в
   `NativePermissionRules` и авто-детект изменений проектного файла правил.
2. **Встроенный Dev-server Preview** — панель живого предпросмотра локального
   dev-сервера (localhost-порт) прямо рядом с чатом с передачей в черновик чата
   ошибок консоли/сети, выбранного DOM-элемента и скриншота области.
3. **Интерактивные Agent Pages** — модельный инструмент `render_page` для отображения
   интерактивных HTML/JSON-форм, диаграмм и выборов внутри изолированного `sandbox` iframe
   в чате с возвратом структурированного ответа пользователя обратно агенту.
4. **MCP OAuth-клиент и UI-управление Skills/командами** — поддержка OAuth 2.0 (PKCE +
   DCR/CIMD) для удалённых HTTP MCP-серверов Native и CRUD-интерфейс в Settings для
   пользовательских/проектных `SKILL.md` и prompt-команд.

### Что явно не входит

- Нативные клиенты (Electron Desktop, Capacitor iOS/Android, VS Code extension).
- Внешний облачный Private Relay / QR-сопряжение.
- Интеграция с Linear и другими внешними трекерами кроме уже реализованных GitHub/GitLab.
- Внешний публичный шаринг Agent Pages по PIN-ссылке для сторонних пользователей
  (go-chamber остаётся строго single-user).
- Полноценный автономный browser-use / Playwright-управление сторонними сайтами от имени
  агента (Preview работает только с явно указанными локальными dev-серверами владельца).

---

## Блок 11.1 — Safety Net и шаблоны Bash-разрешений

### Проблема и текущее состояние
Сейчас в `internal/domain/native_permission.go` и `internal/app/native_permission_rules.go`
есть 3 режима Native (`read-only`, `auto`, `full-access`) и правила `allow`/`ask`/`deny`
по имени инструмента и пути ресурса. Для `bash` нет шаблонов по тексту команды, поэтому
владельцу приходится либо подтверждать каждый `go test` / `git status`, либо открывать
`full-access`.

### Детальный дизайн
- **Домен (`internal/domain/native_permission.go`, только stdlib):**
  - Добавить классификатор команд `ClassifyShellCommand(cmd string) ShellSafetyAssessment`
    (pure Go лексер/парсер shell-токенов без запуска `sh`):
    - разбивает пайплайны/списки (`&&`, `||`, `;`, `|`, subshell `$()`, backticks);
    - распознаёт заведомо безопасные read-only/dev команды (`git status`, `git diff`,
      `git log`, `go test`, `npm test`, `rg`, `ls`, `cat`, `wc` и т.д. без редиректов записи);
    - жёстко помечает как **risky / require approval** деструктивные или выходящие за
      workspace операции: `rm -rf`, `git push --force`, `git reset --hard`, `git clean -fdx`,
      `sudo`, `chmod`/`chown`, `curl|sh`, `dd`, `mkfs`, запись вне `cwd`, произвольный
      `eval`/`exec`, подстановки неизвестных команд в `$()`.
  - Расширить `NativePermissionRule` (обратно совместимо):
    - для `Tool == "bash"` поле `Pattern` поддерживает префиксные/glob-шаблоны команды
      (например `go test *`, `npm run *`, `git status`);
    - правило `deny` по-прежнему имеет абсолютный приоритет в любом режиме, включая `full-access`.
  - Новый режим разрешений Native: `safety-net` (наравне с `read-only`, `auto`, `full-access`):
    - в `safety-net` правки файлов внутри workspace и безопасные команды проходят без
      запроса; всё, что `ClassifyShellCommand` пометил как risky, а также запись вне
      workspace, удаление/перезапись git-истории, `web_fetch` к новым хостам и `worktree` —
      автоматически уходит в обычный UI-запрос approval с явным бейджем причины
      («Safety Net: destructive git reset»).
    - `NativeChildPermissionMode`: лестница `read-only < auto < safety-net < full-access`.
- **App / SQLite / HTTP / UI:**
  - Хранение правил в существующей таблице `native_permission_rules` (при необходимости
    миграция `0066_native_permission_patterns.sql` для поля `match_kind` или индекса).
  - Авто-обнаружение изменений `.agents/native-permissions.json` (и `opencode.json(c)`)
    по mtime/hash с ненавязчивым баннером в UI «Project rules changed — review & apply»
    (без тихого самоприменения без согласия владельца — сохраняем границу безопасности).
  - В карточке approval для `bash` добавить кнопку «Allow pattern…» (предлагает безопасный
    шаблон команды, например `go test ./...`, с редактированием перед сохранением в правила).
  - В переключателе режима Native-сессии добавить `Safety Net` с понятным описанием.

---

## Блок 11.2 — Встроенный Dev-server Preview (DOM и ошибки в чат)

### Проблема и текущее состояние
В `internal/adapters/http/preview.go` уже реализован безопасный просмотр статических файлов
рабочего дерева (`GET /api/sessions/{id}/preview`), но нет встроенного предпросмотра
работающего локального dev-сервера (Vite/Next/Go/Storybook) с быстрой передачей визуального
и консольного контекста обратно в чат.

### Детальный дизайн
- **Безопасность и границы (критично):**
  - Проксируются **только** loopback-адреса (`127.0.0.1`, `[::1]`, `localhost`) и только
    порты, явно выбранные владельцем в UI (или обнаруженные из списка локально слушающих
    портов текущего пользователя с явным подтверждением).
  - Никакого SSRF к внешним/LAN/metadata IP: `DialContext` жёстко проверяет `ip.IsLoopback()`.
  - Превью изолируется на отдельном same-site origin или через строгий reverse-proxy
    маршрут `/api/preview-proxy/{targetId}/*` с зачисткой кук/auth-заголовков `go-chamber`
    (`Authorization`, `Cookie` сессии `go-chamber` никогда не утекают в dev-сервер).
- **Backend (`internal/app/dev_preview.go`, `internal/adapters/http/dev_preview.go`):**
  - Реестр активных preview-целей в памяти (привязаны к папке/сессии, без персистентных
    секретов): `POST/GET/DELETE /api/sessions/{id}/dev-preview`.
  - Reverse proxy HTTP + WebSocket (для Vite HMR / hot reload) на `127.0.0.1:<port>`.
  - Опциональная инжекция лёгкого офлайн bridge-скрипта (только при включённом режиме
    инспектора и только в `text/html` ответы) для:
    - перехвата `console.error`, `window.onerror`, `unhandledrejection` и failed `fetch` (4xx/5xx);
    - клик-инспектора DOM (возвращает CSS-селектор, тег, текст, bounding box, computed styles);
    - передачи этих данных в родительское окно `go-chamber` через `postMessage` со случайным
      nonce на сессию.
- **Web UI (`web/src/components/preview/`):**
  - Вкладка **Preview** в dock рядом с Terminal / Changes / Files / Trajectory.
  - Адресная строка (порт + путь), кнопки Reload, Viewport presets (Desktop / Tablet / Mobile),
    **Pick element**, **Send console errors (N)**, **Capture screenshot**.
  - Выбранный элемент, лог ошибок или скриншот (через существующий механизм вложений
    изображений Native/Claude/Codex) вставляются карточкой прямо в черновик композера.

---

## Блок 11.3 — Интерактивные Agent Pages

### Проблема и текущее состояние
Сейчас агент может задавать вопросы только через структурированный `ask_user` (список
текстовых опций). Для сложных решений (сравнение макетов UI, настройка матрицы параметров,
интерактивный выбор по диаграмме/таблице) текстового `ask_user` недостаточно.

### Детальный дизайн
- **Домен (`internal/domain/agent_page.go`, только stdlib):**
  - Сущность `AgentPage`: `ID`, `SessionID`, `TurnID`, `Title`, `Kind` (`html` | `form`),
    `Body` (ограниченный размер ≤ 128 KiB), `Schema` (опциональная JSON-схема ответа),
    `Status` (`open` | `submitted` | `dismissed`), `Response` (JSON), `CreatedAt`, `AnsweredAt`.
- **Модельный инструмент (`render_page`, группа `interaction`):**
  - Регистрируется в `ToolRegistry` (доступен Native; `NeedsApproval = false`).
  - Режимы:
    - **display-only (`wait_for_response: false`)** — рендерит интерактивную карточку
      (график, макет, таблицу) прямо в ленте чата и сразу возвращает модели `{"pageId": ...}`;
    - **interactive (`wait_for_response: true`)** — публикует запрос ожидания ответа
      (через существующий механизм `Request` / `EventRequestOpened`, чтобы работал
      общий Request Tray, Overview и Web Push!), блокирует tool-вызов до сабмита или
      отмены пользователем и возвращает JSON ответа модели.
- **Изоляция и безопасность:**
  - Вся отрисовка в UI идёт строго в `<iframe sandbox="allow-scripts allow-forms">`
    (без `allow-same-origin`, без `allow-top-navigation`, со строгим CSP `default-src 'none';
    style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:;` — **ноль** сетевых
    запросов и **ноль** доступа к DOM/токенам `go-chamber`).
  - Небольшой встроенный JS-мостик внутри `srcdoc` предоставляет странице один метод
    `window.chamber.submit(payload)` → `parent.postMessage({type: 'agent-page:submit', nonce, payload})`.
- **Хранение и API:**
  - SQLite-миграция `0067_agent_pages.sql` (`agent_pages`), привязка к `EraseSession`
    и включение метаданных в `sessionexport`.
  - `GET /api/sessions/{id}/pages`, `POST /api/sessions/{id}/pages/{pageId}/respond`.

---

## Блок 11.4 — MCP OAuth-клиент и UI-управление Skills / командами

### Проблема и текущее состояние
- `go-chamber` уже умеет быть OAuth 2.0 **сервером** для `/api/mcp`, но его собственный
  MCP-клиент (`internal/adapters/mcpclient`) поддерживает только stdio и HTTP без OAuth-флоу.
- Каталог `skills` (`GET /api/native/skills`) сейчас только read-only; редактировать
  пользовательские skills и команды приходится вручную в файловой системе.

### Детальный дизайн
- **MCP OAuth-клиент (удалённые HTTP MCP-серверы):**
  - Обнаружение OAuth-метаданных по RFC 9728 / RFC 8414 (с SSRF-защитой в `DialContext`,
    аналогичной `internal/adapters/nettools` и `internal/adapters/oauth`).
  - Авторизация через PKCE (S256) + Dynamic Client Registration (или вручную указанный
    `client_id`): кнопка **Connect / Re-authorize** в Settings → Native MCP открывает
    OAuth-окно, callback возвращается на `/api/native/mcp/{name}/oauth/callback`.
  - Токены хранятся изолированно (отдельный файл `0600` в `<data>/native/mcp-oauth/` или
    таблица в миграции `0068_native_mcp_oauth.sql` с явным исключением из экспортов и
    логов; автоматический refresh при 401 перед `Prepare`).
- **UI-управление Skills и пользовательскими командами:**
  - В **Settings → Integrations & permissions → Native skills**:
    - просмотр полного текста `SKILL.md`, переключение enabled/disabled на уровне личных
      настроек, создание нового личного/проектного skill (валидация имени и YAML frontmatter,
      запись через `os.OpenRoot` без выхода за `.agents/skills` / `~/.agents/skills`),
      редактирование и удаление (с подтверждением).
  - Показ источника приоритета (`project/.agents > project/.claude > project/.codex > user`)
    и немедленная переиндексация в `/` меню композера без перезапуска сервера.

---

## Этапы реализации и критерии готовности

1. **Этап 1 (11.1 — Safety Net + Bash patterns):**
   - Unit-тесты классификатора команд (≥ 40 кейсов: безопасные, пайпы, subshell, опасные,
     обход через quoting/redirects) + правила `NativePermissionRules`.
   - E2E: `e2e/tests/native-safety-net.spec.ts` (безопасная команда проходит без промпта,
     опасная вызывает approval, «Allow pattern» сохраняет правило и пропускает повтор).
2. **Этап 2 (11.2 — Dev-server Preview):**
   - Go-тесты loopback-валидации, зачистки auth-заголовков, HTTP/WS proxy.
   - E2E: `e2e/tests/dev-preview.spec.ts` (локальный тестовый HTTP-сервер, открытие во
     вкладке Preview, перехват console.error, вставка элемента/ошибки в черновик чата).
3. **Этап 3 (11.3 — Agent Pages):**
   - Domain/app/sqlite тесты, проверка CSP и sandbox-атрибутов iframe.
   - E2E: `e2e/tests/agent-pages.spec.ts` (Native вызывает `render_page`, пользователь
     заполняет форму в iframe, ответ возвращается в ход агента).
4. **Этап 4 (11.4 — MCP OAuth & Skills UI):**
   - Тесты OAuth PKCE/refresh/SSRF-защиты против mock OAuth+MCP сервера.
   - E2E: `e2e/tests/native-skills-manage.spec.ts` и `e2e/tests/native-mcp-oauth.spec.ts`.

## Зависимости и оценка сложности

| Подблок | Новые внешние зависимости | Миграция | Оценка |
|---|---|---|---|
| 11.1 Safety Net + Bash patterns | Нет (stdlib) | `0066` *(опционально)* | **M** |
| 11.2 Dev-server Preview | Нет (`net/http/httputil`) | — | **M–L** |
| 11.3 Agent Pages | Нет (stdlib + iframe) | `0067` | **M** |
| 11.4 MCP OAuth & Skills UI | Нет (`golang.org/x/oauth2` уже в `go.mod`) | `0068` | **M** |
