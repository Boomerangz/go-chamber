# PLAN10 — Актуализация документации и гигиена репозитория

Связь с [PLAN.md](PLAN.md): пункт 10 макроплана (Волна 2, приоритет **P0**).
Зависимостей нет; выполняется первым шагом перед началом реализации крупных фич Волны 2.

## Цель и границы

За декабрь 2026 года (Волна 1: `PLAN1`–`PLAN3`, `PLAN6`–`PLAN9`, GitHost-доска,
Multi-run/Fusion, Terminal v2, Office, Trajectory, ACP/SDK/Headless) проект кратно
вырос, но ключевые обзорные документы и правила репозитория отстали от реального
состояния `main`. Кроме того, в рабочем дереве обнаружен неотслеживаемый файл `openkey`.

Цель плана — вернуть документации статус достоверного источника правды и закрыть
риски случайной утечки локальных секретов.

### Что входит

1. **Аудит рабочего дерева и `.gitignore`:**
   - Проверить происхождение неотслеживаемого файла `openkey` в корне репозитория
     (убедиться, что он не попадал в историю git; если это локальный ключ — вынести
     за пределы репозитория или добавить явные шаблоны для локальных key-файлов в `.gitignore`).
   - Проверить прочие неотслеживаемые файлы и зафиксировать политику:
     - `/.claude/launch.json` (локальный scratchpad) и `/docs/design-concepts/`
       (тяжёлые бинарные макеты) — в `.gitignore`;
     - `.impeccable/critique/*.md` — коммитятся в репозиторий по сложившейся практике
       (`3f25679b`).
2. **Актуализация [PRODUCT.md](PRODUCT.md):**
   - Обновить состав агентов и ролей: Claude Code, Codex CLI, OpenCode и Native Go-агент.
   - Отразить ключевые пользовательские поверхности: Web/PWA, MCP-сервер (OAuth 2.0),
     Headless CLI (`run`), ACP (`acp`), SDK JSON-RPC (`rpc` / `/api/rpc`).
   - Обновить список возможностей: Multi-run/Fusion, Session Goals, Scheduled Tasks,
     GitHub/GitLab Issues & PRs board, Walkthrough & Auto-review, Project Knowledge,
     Workspace Browser / Office previews, Trajectory Inspector, Terminal v2 (WebRTC + x/vt).
3. **Актуализация [AGENTS.md](AGENTS.md):**
   - Синхронизировать перечень адаптеров (`internal/adapters/*`) и слоёв с реальным деревом
     (добавить `native`, `nativetools`, `nettools`, `office`, `hooks`, `mcp`, `mcpclient`,
     `githost`, `acp`, `headless`, `sdk`, `jsonrpc`, `terminalscreen`).
   - Проверить актуальность ссылок на документы (`docs/extensions.md`, `docs/acp.md`,
     `docs/cli.md`, `docs/sdk.md`, `docs/session-log-format.md`).
4. **Актуализация [docs/native-openchamber-parity.md](docs/native-openchamber-parity.md):**
   - Перенести в колонку «Что уже есть» функции, реализованные после 3 декабря 2026:
     - `apply_patch`, `read_image`, каталог `skills` (read-only UI + `skill` tool);
     - `web_search` / `web_fetch`;
     - фоновые shell jobs, persistent shell, `todo_write`, `goal`/`schedule` tools;
     - Agent presets, command hooks, prompt-команды;
     - Workspace file browser, Office preview/convert, Trajectory Inspector, Feedback;
     - экспорт сессий (`go-chamber-session` v1 JSONL/ZIP), кросс-сессионный поиск и сообщения;
     - профили моделей, retry-политики, write-only credentials.
   - В колонке «Что ещё проверить или реализовать» оставить только реально открытые
     разрывы и связать их с `PLAN4`, `PLAN5` и `PLAN11`.
5. **Единый индекс документации (`docs/README.md` или оглавление в корневом README):**
   - Краткая карта всех документов в `docs/` и режимов запуска (`serve`, `run`, `acp`, `rpc`).

### Что не входит

- Изменение продакшен-кода, тестов, API или UI.
- Переписывание исторических ревью (`docs/review-2026-12*.md`) и завершённых
  планов Волны 1 (`PLAN1`–`PLAN3`, `PLAN6`–`PLAN9`).

## Этапы и критерии готовности

1. **Этап 1 — Гигиена и безопасность рабочего дерева:**
   - `git log --all -- openkey` пуст; файл `openkey` убран из корня репо (перенесён в
     пользовательскую директорию вне git) и/или защищён правилом в `.gitignore`.
   - `git status` не содержит случайных секретов или временных артефактов.
2. **Этап 2 — Обновление `PRODUCT.md`, `AGENTS.md`, `docs/native-openchamber-parity.md`:**
   - Все упомянутые файлы, флаги, эндпоинты и команды проверены по коду.
   - Нет битых относительных ссылок между markdown-документами.
3. **Этап 3 — Проверка:**
   - Убедиться, что изменение документации не ломает существующие проверки и
     контрактные тесты.

## Оценка сложности

**XS** (1 небольшой PR, только документация и `.gitignore`).
