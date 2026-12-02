# go-chamber

Локальный однопользовательский веб-UI для Claude Code, Codex CLI, OpenCode и нативного Go-агента.
Go-бэкенд (один бинарник, фронт встроен через `embed`) + React/Vite/TS в `web/`.
CLI-адаптеры запускают штатные процессы: `claude -p` (stream-json), `codex app-server`
(JSON-RPC), OpenCode. Их токены подписки не читаем — используется логин самого CLI.
Native работает напрямую через OpenAI-compatible протоколы: собственный device OAuth
Codex (отдельный credential file) и API key OpenRouter. Контекст хранится в SQLite;
настройка, каталоги моделей и границы возможностей описаны в `docs/native-runtime.md`.

## Клиенты
- **Веб-UI (`web/`) заморожен**: остаётся для телефона и удалённого браузера, новых фич не
  получает. Его линт, Vitest и Playwright не входят в `make check` и запускаются по требованию
  (`make check-web`).
- **Нативный клиент для macOS — `desk/`**: Swift/AppKit, SwiftPM-пакет, собирается из командной
  строки (`swift build`, `swift test`), без проекта Xcode. Тулчейн Xcode допустим: библиотеки на
  XCTest (например, `swift-snapshot-testing`) можно брать. Ходит в API по URL + токену, как веб.
  Новые фичи — здесь.
  Готовая библиотека берётся только там, где дотягивает до планки качества; иначе пишем своё.

## TDD
- Red → green → refactor. Продакшен-код пишется только под падающий тест.
- Баг-фикс начинается с теста, воспроизводящего баг.
- Изменение поведения без теста не принимается.

## DDD — слои, зависимости только внутрь
- `internal/domain` — сущности и value objects (Session, Turn, Item, AgentRequest,
  QuotaSnapshot, Worktree, Terminal), доменные события, инварианты.
  Без I/O, без внешних пакетов — только stdlib.
- `internal/app` — use cases (StartSession, SendMessage, ResumeSession, AnswerRequest,
  InterruptTurn, OpenTerminal, CreateWorktree…) и порты — интерфейсы `AgentRuntime`,
  `SessionRepo`, `EventBus`, `PTYFactory`, `GitRepo`, `Notifier`, `Clock`.
  Зависит только от `domain`.
- `internal/adapters/*` — реализации портов: `claude`, `codex`, `sqlite`, `pty`, `git`,
  `webpush`, `http`. Протокольные типы CLI не покидают свой адаптер: anti-corruption layer
  переводит их в доменные.
- `internal/wire` — опубликованный язык HTTP API: тела запросов, ответы и кадры сокетов сверх
  доменных сущностей, коды ошибок, `ProtocolVersion`. Хендлеры `adapters/http` говорят на нём,
  анонимных структур в хендлерах не заводим. `wire.Published()` — список всего, что видят клиенты.
- `cmd/go-chamber` — composition root: единственное место, где адаптеры связываются с app.
- Единый язык: Session / Turn / Item / Request / Quota — одинаково в коде, API и UI.

## SOLID
- Интерфейсы маленькие и объявляются на стороне потребителя (ISP, DIP).
- Новый агент — новый адаптер `AgentRuntime` без правок `domain`/`app` (OCP).
- Один пакет — одна причина изменения (SRP).
- Все реализации порта проходят общий контрактный тест (LSP).

## Пороги покрытия (гейт падает ниже)
Go-пороги задаёт и проверяет `scripts/coverage-gate`, пороги клиента — `scripts/desk-coverage-gate`.

| Область | Порог |
|---|---|
| `desk/Sources/ChamberCore` (чистая логика) | ≥ 95% строк |
| `desk/Sources/ChamberVM` (view-модели) | ≥ 90% строк |
| `desk/Sources/ChamberClient` (сеть) | ≥ 80% строк |
| прочие модули `desk/Sources` | ≥ 85% строк; сгенерированный код, `ChamberUI`, `ChamberPlatform`, `ChamberDesk` не считаются |
| Web `src/stores`, `src/lib`, карточки запросов (Vitest) | ≥ 80% строк и ветвей |

## Мутационное тестирование
**Временно выключено из пайплайна** (`make check`) и из обязательных шагов агентов: вместе с
параллельными прогонами тестов агентов оно съедало всю память машины. Запускать только вручную
(`make mutate`), по одному, когда больше ничего не гоняется. Пороги и подводные камни gremlins/Stryker —
скилл `mutation-testing`. Код, который шлёт сигналы по списку процессов (`adapters/pty/session_*.go`),
под мутации не отдавать: мутант разослал SIGHUP чужим процессам пользователя.

## E2E
- Нативный клиент: каждая фича — минимум один сценарий в `desk/Tests`, написанный первым:
  настоящий сервер (`go build` без `embedweb`) с фейковыми CLI (`testutil/fakeclaude`,
  `testutil/fakecodex`) против настоящих клиента и view-моделей, без окна. Меняется
  отрисовка — ещё снимок вида.
- Снимки видов — `desk/Tests/ChamberUITests`: вид рисуется без окна и сравнивается с PNG из
  `__Snapshots__`. Эталона нет — он записывается; переписать все — `SNAPSHOT_RECORD=1`.
  Новый или изменившийся эталон обязательно открыть и посмотреть глазами: зелёный тест говорит
  только «не изменилось». При расхождении рядом остаётся `<имя>.failed.png`.
- После каждой фазы клиента — `make desk-app` и ручной прогон по `docs/smoke-desktop.md`.
- Веб (заморожен): Playwright против собранного бинарника с теми же фейками, включая мобильный
  вьюпорт; гоняется через `make check-web`.
- Перед релизом — `make check-all` и ручной smoke на реальных `claude`/`codex` (`docs/smoke.md`).

## Контракт API для клиентов
- `internal/wire/testdata/*.json` — эталон каждого опубликованного типа, заполненного целиком.
  Изменил форму JSON — `go test ./internal/wire -update`, просмотри diff эталонов.
- Swift-типы и константы протокола клиента генерируются из Go:
  `desk/Sources/ChamberWire/*.generated.swift` (константы — пространство имён `Wire`).
  Перегенерация: `go test ./internal/tools/swiftwire -run TestCommittedSwiftIsCurrent -update`;
  `go test ./...` падает, если файл устарел. Swift-тесты декодируют каждый эталон.
- Ломающее изменение API — поднять `wire.ProtocolVersion`.
- Эталоны входят в штамп веба (`web/.contract-stamp`): после их изменения `make check` просит
  прогнать `make check-web`.

## Контрактные тесты протоколов
- Golden-транскрипты реальных CLI лежат в `internal/adapters/*/testdata`.
- При обновлении версии CLI — перезаписать фикстуры и прогнать `scripts/codex-schema-check`.
- Источник истины для Codex — сгенерированная схема (`codex app-server generate-json-schema`),
  а не документация.

## Definition of Done
`make check` зелёный: Go (`golangci-lint`, тесты с `-race`, пороги покрытия), клиент `desk/`
(`swift format lint`, `swift test`) и сверка штампа веба; сценарий для новой фичи есть.
Тронут `web/`, `e2e/` или эталоны `internal/wire` — ещё `make check-web` (он обновляет штамп).

## Подводные камни
- Go-пакет `web` без тега `embedweb` отдаёт заглушку: `go test ./...` работает без
  `npm run build`, а `make build` встраивает настоящий `web/dist`.
- Swift на одних Command Line Tools: XCTest нет (только Swift Testing), макросов `#Preview` и
  `@Entry` нет. SwiftPM не передаёт компилятору плагин макросов Swift Testing — без
  `-Xswiftc -plugin-path …/host/plugins/testing` `@Test` не компилируется; `make test-desk`
  передаёт его сам. С тулчейном Xcode флаг не нужен, но и не мешает. Пока лицензия Xcode не
  принята, `swift` падает везде; обход — `DEVELOPER_DIR=/Library/Developer/CommandLineTools`.
- Тесты и линт ограничены 4 воркерами (`-p 4`, `-j 4`): на машине параллельно работают агенты.
