# Remote TUI / CLI Client (`dsx-tui`)

`dsx-tui` — отдельный лёгкий полноэкранный TUI-клиент (`cmd/dsx-tui`) для удалённой работы с одним или несколькими серверами `dsx`. Не тянет серверные адаптеры, SQLite и встроенный `web/dist`.

## Сборка

```bash
make build-cli
# -> bin/dsx-tui
```

## Управление серверами

```bash
# Добавить удалённый сервер (auto: пробует WebRTC, при недоступности падает на HTTP+WS)
dsx-tui server add homedsx \
  -url https://homedsx.example.com \
  -token-env HOMEDSX_TOKEN \
  -transport auto \
  -signaling-url https://signal.example.com \
  -default

# Добавить локальный сервер с чтением токена прямо из файла
dsx-tui server add local \
  -url http://127.0.0.1:7777 \
  -token-file ~/.dsx/token \
  -transport http

# Список, переключение дефолтного сервера, проверка подключения и WebRTC-диагностика
dsx-tui server list
dsx-tui server default homedsx
dsx-tui server test homedsx
dsx-tui server remove local
```

## Запуск TUI

```bash
dsx-tui                               # Сервер -> Каталог (Recent + FS) -> Сессия -> Чат
dsx-tui -l                            # Сразу вернуться в последнюю сессию
dsx-tui -s homedsx -d ~/Develop       # Открыть список сессий в указанном удалённом каталоге
dsx-tui -s homedsx -session <id>      # Подключиться напрямую к сессии
dsx-tui -s homedsx -d ~/proj -new -agent claude -model claude-opus-4
```

В рамках одного запуска активна одна сессия. Черновик и история ввода хранятся отдельно для каждой пары сервер–сессия до выхода из клиента. Для смены сессии используйте `/session`, для смены каталога — `/folder`, для смены сервера — `/server`.

При добавлении сервера `Ctrl+T` открывает параметры транспорта и rendezvous. В чате `/transport` показывает ID сессии и параметры текущего соединения.

## Конфигурация (`~/.config/dsx-tui/config.yaml`, mode `0600`)

```yaml
default_server: homedsx

servers:
  homedsx:
    url: https://homedsx.example.com          # Опционально, если задан signaling_url
    token_env: HOMEDSX_TOKEN                  # Или token / token_file
    transport: auto                           # auto | webrtc | http
    signaling: auto                           # auto | direct | rendezvous
    signaling_url: https://signal.example.com # Опциональный внешний zero-trust relay
    signaling_secret: ""                      # Опционально; по умолчанию берётся token
    ice_servers:
      - urls: ["stun:stun.l.google.com:19302"]
    interface: ""                             # Опциональный биндинг локального NIC (split-VPN)
    webrtc_timeout: 12s
    default_agent: claude
```

Навигационные recents (`lastServer`, `lastDir`, `lastSessionId`, `recentDirs`) хранятся отдельно в `~/.local/state/dsx-tui/state.json`.

## WebRTC и Zero-Trust Rendezvous (`dsx signal`)

1. **Direct HTTP signaling (`POST /api/remote/rtc`)**: клиент делает один аутентифицированный HTTPS-запрос SDP offer → answer, после чего весь трафик (`/api/*` по DataChannel `chamber-api-v1` и события по `chamber-events-v1`) идёт напрямую P2P по UDP/DTLS/SCTP, минуя нестабильный HTTP-туннель.
2. **External Zero-Trust Rendezvous**: если HTTPS-туннель до `homedsx` нестабилен или недоступен совсем, можно поднять минимальный stateless-брокер на любом публичном хосте:
   ```bash
   dsx signal -addr :8787
   ```
   И указать `-rtc-signaling-url https://signal.example.com` (или в `PUT /api/settings/webrtc` → `signalingUrl`) на сервере `dsx serve` и `signaling_url` в конфиге `dsx-tui`.
   - Брокер видит только непрозрачный `roomID = HMAC-SHA256(secret, "chamber-rtc-room-v1")` и зашифрованный `AES-256-GCM` SDP (ключ `HKDF-SHA256`), никогда не получая токен или ICE-реквизиты.
   - При пустом `url` и заданном `signaling_url` клиент подключается напрямую по WebRTC вообще без публичного HTTP-доступа к `homedsx`.

## Горячие клавиши и slash-команды

- **Палитра и навигация**: `Ctrl+P` / `Ctrl+K` — универсальная Command Palette с поиском по всем действиям; `↑/↓`/`j/k` и **колесо мыши** — прокрутка везде; `Alt+M` (`/mouse`) — переключить захват мыши vs нативное выделение текста.
- **Пикеры папок и сессий**: `Enter` открыть/войти, `Space`/`o` открыть текущую папку, `/` live-фильтр (со стрелками и `Enter` прямо из поиска), `g` ввести путь, `h` скрытые папки, `s` сменить сервер, `n` новая сессия, `a` архивные, `Esc` вернуться в активный чат.
- **Чат**: `Enter` отправить (или **steer**, если ход идёт), `↑`/`↓` история промптов, `Alt+Enter`/`Ctrl+J` перенос строки, `Ctrl+U` удалить текст до начала строки, `Shift+Tab` выбрать режим разрешений, `Ctrl+C` остановить ход, очистить черновик или выйти из пустого чата, когда агент свободен, `Esc` остановить ход (`interrupt`), `Ctrl+O` раскрыть/свернуть все tool calls/diffs, `Ctrl+T` фокус и точечное раскрытие отдельного tool-блока, `Ctrl+B` (`/sidebar`) панель контекста (цель, задачи, расход, файлы), в узком окне открывается поверх чата, `Ctrl+G` (`/diff`) инспектор диффов, `PgUp`/`PgDn`/колесо мыши — прокрутка с автодогрузкой истории, `Ctrl+D` выйти из чата с пустым вводом, если ход завершён, или удалить символ справа при редактировании, `Ctrl+Q` выход.
- **Запросы агента**. Пока ждёт подтверждение, панель запроса занимает место ввода. Для разрешения используйте `←/→` и `Enter` или `a` разрешить один раз, `s` разрешить на сессию, `Esc`/`d` отклонить, `r` отклонить с комментарием, `v` открыть подробности. Для вопросов используются `↑/↓`, `Space` для множественного выбора и `Enter`.
- **Повтор отправки**. Если подтверждение не получено, текст остаётся в поле. `Ctrl+E` открывает ошибку целиком. Проверьте историю чата перед повторной отправкой через `Enter`.
- **Дополнение**. Стрелки прокручивают весь список. `Tab` подставляет выделенную команду или путь. `Enter` может сразу открыть выбранную встроенную команду. `/model` ищет в каталоге моделей и меняет выбор в текущей сессии.
- **Slash-команды**: `/palette`, `/server`, `/folder`, `/session`, `/new`, `/fork`, `/diff`, `/sidebar`, `/model`, `/mode`, `/transport`, `/reconnect`, `/expand`, `/collapse`, `/copy`, `/mouse`, `/help`, `/quit` + `@file` и серверные `/commands` с автодополнением.

## Проверка в терминале

Команда `scripts/dsx-tui-smoke` требует Go, Python 3 и tmux. Она собирает временные бинарники и проверяет ввод, меню команд и моделей, отказ от команды, diff, панель контекста, два проекта и повтор отправки после разрыва связи. Для прогона используются локальный сервер и тестовый Claude CLI.
