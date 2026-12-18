# PLAN.md — макроплан развития go-chamber

## Контекст

`go-chamber` — локальный single-user web-UI, супервизор CLI-агентов (Claude Code,
Codex, OpenCode) и встроенный Native Go-харнесс в одном бинарнике.

- **Волна 1** (17–18 декабря 2026) закрыла базовые разрывы Native как харнесса
  относительно `deepseek-harness` (`PLAN1`–`PLAN3`, `PLAN6`–`PLAN9`).
- **Волна 2** (составлена 18 декабря 2026 по итогам анализа кодовой базы и сравнения
  с **OpenChamber** и **DeepSeek Harness**) возвращает в работу оркестрацию и LSP,
  закрывает ключевые продуктовые разрывы с OpenChamber, приводит документацию и
  репозиторий в порядок и задаёт план декомпозиции разросшихся пакетов `internal/app`
  и `internal/adapters/http`.

### Вне рамок (исключено по решению владельца)

- desktop-приложение (Electron/WebView) и нативные мобильные клиенты;
- i18n;
- TTS/voice;
- IM-коннекторы (Slack/Telegram/Feishu);
- LiveShare;
- plugin marketplace и Creator Mode с горячей генерацией плагинов;
- SSH exec hosts и внешний Private Relay-сервер;
- общий computer use / автономный browser-use;
- полноценный workspace-write sandbox на всех ОС (кроме read-only Seatbelt на macOS и
  Safety Net на уровне политик команд);
- встраивание новых LLM-провайдеров в Native (кроме Codex OAuth и OpenRouter).

### Общие ограничения

- Слои `domain → app → adapters`, типы протоколов не покидают адаптеры.
- Новая логика и поведение — через падающий тест (TDD); для пользовательских фич
  нужен минимум один e2e-сценарий.
- Один Go-бинарник, офлайн-фронтенд, никаких CDN-зависимостей.
- Сохранять совместимость существующих сессий, API, MCP-инструментов и UI-контрактов.
- Сначала переиспользовать существующие механизмы (`ToolRegistry`, `HookRunner`,
  `NativePermissionRules`, `mcpclient`, SQLite-репозитории, `EventBus`, `preview`).
- Последовательность SQLite-миграций Волны 2 начинается после
  `0063_session_step_limit.sql` (`0064+`).
- В рамках планирования меняются только файлы планов; продакшен-код не трогаем.

---

## Волна 1 (завершена на `main` @ `409744b8`)

| № | Пункт | Цель | Приоритет | Статус | Коммит | Детальный план |
|---|---|---|---|---|---|---|
| 1 | Расширяемость и композиция агентов | `ToolRegistry`, `HookRunner`, command hooks, `CommandRegistry`, `AgentPresets` | P0 | **Реализовано** | `2ca5f6fd` | [PLAN1.md](PLAN1.md) |
| 2 | Базовые инструменты Native | `apply_patch`, `read_image`, каталог `skills` и tool `skill`, `web_search`/`web_fetch` | P0 | **Реализовано** | `d320ae11` | [PLAN2.md](PLAN2.md) |
| 3 | Исполнение и гигиена цикла Native | Фоновые jobs, persistent shell, таймауты, `repeat-tool-reminder`, `todo_write`, `goal`/`schedule` tools | P0 | **Реализовано** | `33d86827` | [PLAN3.md](PLAN3.md) |
| 6 | Поверхности запуска | Headless CLI (`run`), ACP v1 (`acp`), SDK JSON-RPC (`rpc` и `POST /api/rpc`) | P1 | **Реализовано** | `26f08607` | [PLAN6.md](PLAN6.md) |
| 7 | Сессии и кросс-сессионные связи | Формат `go-chamber-session` v1, JSONL/ZIP-экспорт, `session_search`/`session_read`/`session_send_message`, refs | P1 | **Реализовано** | `22dccf81` | [PLAN7.md](PLAN7.md) |
| 8 | Документы и UI-инспекторы | Файловый браузер и безопасные превью, Office render/convert, Trajectory Inspector, Feedback | P2 | **Реализовано** | `6e92c1ee` | [PLAN8.md](PLAN8.md) |
| 9 | Настройка моделей Native | Bounded retries, профили/дефолты моделей, `stepLimit`, write-only управление credentials | P2 | **Реализовано** | `a8f09e11` | [PLAN9.md](PLAN9.md) |

Пост-ревью стабилизация Волны 1: `17e0eaac`, `4aa9ef77`, `4112d5a9`, `409744b8`.

---

## Волна 2 (активный план развития)

| № | Пункт | Цель | Приоритет | Статус | Зависимости | Миграции | Детальный план |
|---|---|---|---|---|---|---|---|
| 10 | Документация и гигиена репозитория | Синхронизация `PRODUCT.md`, `AGENTS.md`, `docs/native-openchamber-parity.md`, индекс `docs/README.md`; аудит `openkey` и `.gitignore` | P0 | **Реализовано** | — | — | [PLAN10.md](PLAN10.md) |
| 5 | Оркестрация и вложенные субагенты | Вложенные Native-субагенты (`Depth <= 2`, лимит на дерево, `list_agents`), общая доска задач (`team_task_*`), декларативный `workflow`/fan-out, делегирование Native → Claude/Codex/OpenCode | P0 | **Реализовано** | Волна 1 (готово) | `0064` | [PLAN5.md](PLAN5.md) |
| 4 | LSP-навигация по коду | Read-only инструмент `lsp` (`goToDefinition`, `findReferences`, `goToImplementation`, `hover`), stdio-адаптер, настройки personal/project | P1 | **Реализовано** | Волна 1 (готово) | `0065` | [PLAN4.md](PLAN4.md) |
| 11 | Ключевые фичи OpenChamber | Safety Net и шаблоны Bash-разрешений; встроенный Dev-server Preview (DOM/ошибки в чат); интерактивные Agent Pages; MCP OAuth-клиент и UI-управление Skills/командами | P1 | **Реализовано** | Волна 1 (готово) | `0066`–`0067` | [PLAN11.md](PLAN11.md) |
| 12 | Декомпозиция `internal/app` и `internal/adapters/http` | Поэтапное разбиение плоских пакетов (`22.3K` и `6.4K` prod LOC) на подпакеты по bounded contexts без поломки API и с сохранением порогов `coverage-gate` | P2 | **Реализовано** | После крупных фич или параллельно независимыми срезами | — | [PLAN12.md](PLAN12.md) |

## Рекомендуемый порядок выполнения Волны 2

1. **Быстрая гигиена (1 день):** `PLAN10` — актуализация документации и аудит секретов в рабочем дереве.
2. **Главный рывок по харнессу:** `PLAN5` (вложенная оркестрация, доска задач, `workflow`, делегирование во внешние CLI).
3. **Семантика кода и UX-паритет с OpenChamber (можно вести последовательно или параллельно независимыми ветками):**
   - `PLAN4` (LSP-навигация по коду);
   - `PLAN11` по независимым этапам: `11.1 Safety Net + Bash patterns` → `11.2 Dev-server Preview` → `11.3 Agent Pages` → `11.4 MCP OAuth & Skills UI`.
4. **Архитектурная разгрузка:** `PLAN12` (поэтапное выделение подпакетов `internal/app/*` и `internal/adapters/http/*` маленькими PR после стабилизации фич, чтобы не создавать лишних merge-конфликтов).

## Критерии успеха Волны 2

- Документация проекта точно отражает реальный состав функций и контрактов; в рабочем дереве нет неотслеживаемых секретов.
- Native поддерживает вложенное делегирование, командную доску задач, декларативные fan-out сценарии и запуск Claude/Codex/OpenCode как дочерних сессий — реализуя мультиагентную оркестрацию поверх всех четырёх рантаймов.
- Native получает семантическую навигацию по коду через локальные stdio LSP-серверы без внешних JS-рантаймов.
- Закрыты ключевые UX-разрывы с OpenChamber, актуальные для веб-кокпита одного владельца: безопасный полуавтоматический режим `Safety Net`, живой превью локального dev-сервера с передачей ошибок/DOM в чат, интерактивные Agent Pages и полноценное управление MCP OAuth / Skills из UI.
- `internal/app` и `internal/adapters/http` структурированы по поддоменам с прозрачными зависимостями и зелёным `make check` на каждом этапе.
