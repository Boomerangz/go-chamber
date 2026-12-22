# Ручной smoke на настоящих CLI

Перед релизом и после обновления `claude`/`codex`. Тратит немного подписки.

```bash
make build
mkdir -p /tmp/gc-smoke/{data,proj} && echo smoke > /tmp/gc-smoke/data/token
git -C /tmp/gc-smoke/proj init
./bin/go-chamber -addr 127.0.0.1:7799 -data /tmp/gc-smoke/data
# http://127.0.0.1:7799/?token=smoke
```

## Чек-лист

| # | Сценарий | Ожидание |
|---|---|---|
| 1 | Claude: новая сессия в `/tmp/gc-smoke/proj`, «Reply with exactly one word: pong» | стрим, ответ `pong`, `nativeId` сохранён, статус `idle`, полоса квоты |
| 2 | Claude: «Create hello.txt … Use the Write tool» | карточка разрешения + лоток; Allow → файл создан |
| 3 | Claude: «Use AskUserQuestion … Red or Blue» | карточка вопроса; выбор → ответ с выбранным вариантом |
| 4 | `kill -9` процесса `claude` посреди хода | статус `interrupted` (`crashed`) |
| 5 | Новое сообщение после п.4 | процесс поднят с `--resume <тот же id>`, контекст помнит п.1 |
| 6 | Codex: новая сессия, «pong» | стрим, ответ, квота и аккаунт |
| 7 | Codex: команда, требующая сети (`curl -sI https://example.com`) | запрос одобрения; Allow → команда выполнена |
| 8 | Codex: Stop посреди хода | статус `idle` |
| 8a | Codex: «Approvals: ask me», затем команда с сетью | карточка одобрения, даже если в конфиге `auto_review` |
| 8b | Codex: «Approvals: auto-review», новый ход с той же командой | запроса нет, команда выполнена |
| 9 | Терминал: New terminal, `echo $0 $TERM` | shell пользователя, `xterm-256color` |
| 10 | Claude: модель Haiku до первого сообщения, затем Sonnet + effort low, затем Default | процесс с `--model haiku`; дальше тот же PID (смена на лету), контекст сохранён. Точное состояние — `get_settings` → `applied` |
| 11 | Codex: модель из списка + effort low; затем несуществующая модель через API | ход проходит; для несуществующей — ошибка «model is not supported» |
| 12 | Перезапуск go-chamber | история чатов на месте, поиск по тексту сообщений находит сессию |
| 13 | С пользовательскими хуками (`~/.claude`, `~/.codex`): любой запрос | в чате строки «UserPromptSubmit hook», «Stop hook · blocked» с причиной; сообщение пользователя один раз |
| 14 | В завершённой Claude-сессии задать уникальный факт (например, «код проекта amber-42»), затем Session details → Fork → Agent: Codex → Create fork; спросить код проекта. Повторить Codex → Claude и с настроенным OpenCode | новая сессия с `(fork)` и другим агентом, прочитан файл из `<data>/transcripts/`, факт восстановлен из истории; после перезапуска файл и продолжение доступны |

## Прогон 2026-09-25 (claude 2.1.282, codex 0.153.0)

Все 9 пунктов прошли после двух исправлений адаптера Claude (найдены этим прогоном):
ожидание `system/init` до первого сообщения (сессия не стартовала вообще) и
`--permission-prompts host` вместо `--permission-prompt-tool stdio` (разрешения молча
отклонялись). Codex 0.153.0 не принимал `model = "gpt-6-sol"` с ChatGPT-аккаунтом (падал и
сам `codex exec`); в 0.157.0 это исправлено, ход через go-chamber проходит без обёрток, схема
сверена (`scripts/codex-schema-check`). Для п.7 выберите «Approvals: ask me» в шапке чата:
при `auto_review` эскалации одобряет ревьюер Codex и карточка в go-chamber не появляется.
Переключатель действует со следующего хода (п.8a/8b проверены на codex 0.157.0).

Замечено, но не исправлено:
- карточка одобрения изменения файла Codex не показывает путь: в запросе его нет, он в
  элементе `fileChange`, пришедшем раньше;
- глобальные Stop-хуки пользователя (`~/.claude`, `~/.codex`) срабатывают и в сессиях
  go-chamber и добавляют к ходу второй ответ; теперь это видно в чате (п. 13).

## OpenCode

See [OpenCode setup and verified smoke](opencode.md). In an isolated instance:
choose a configured provider/model, verify an answer, read/edit a disposable file,
answer a native permission, restart the backend, and verify context continuation.
Confirm provider/model in the session's stored messages (`/api/session/{id}/message`),
including the `:free` suffix when using a free model. Use native project/agent permissions and a bounded output limit.

## Antigravity (`agy`)

See [Antigravity setup and protocol notes](antigravity.md). In an isolated instance after `agy login`:
start an Antigravity session on a lightweight model (`Gemini Hydrogen` + `low`), verify streamed response and automatic title, refresh Antigravity quotas in **Accounts & quotas**, trigger a shell command permission card and approve/deny it, then fork or restart `go-chamber` and confirm context continuation.
