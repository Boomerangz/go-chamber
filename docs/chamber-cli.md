# Remote TUI / CLI Client (`chamber`)

`chamber` — отдельный лёгкий полноэкранный TUI-клиент (`cmd/chamber`) для удалённой работы с одним или несколькими серверами `go-chamber`. Не тянет серверные адаптеры, SQLite и встроенный `web/dist`.

## Сборка

```bash
make build-cli
# -> bin/chamber
```

## Управление серверами

```bash
# Добавить удалённый сервер (auto: пробует WebRTC, при недоступности падает на HTTP+WS)
chamber server add homechamber \
  -url https://homechamber.example.com \
  -token-env HOMECHAMBER_TOKEN \
  -transport auto \
  -signaling-url https://signal.example.com \
  -default

# Добавить локальный сервер с чтением токена прямо из файла
chamber server add local \
  -url http://127.0.0.1:7777 \
  -token-file ~/.go-chamber/token \
  -transport http

# Список, переключение дефолтного сервера, проверка подключения и WebRTC-диагностика
chamber server list
chamber server default homechamber
chamber server test homechamber
chamber server remove local
```

## Запуск TUI

```bash
chamber                               # Сервер -> Каталог (Recent + FS) -> Сессия -> Чат
chamber -l                            # Сразу вернуться в последнюю сессию
chamber -s homechamber -d ~/Develop   # Открыть список сессий в указанном удалённом каталоге
chamber -s homechamber -session <id>  # Подключиться напрямую к сессии
chamber -s homechamber -d ~/proj -new -agent claude -model claude-opus-4
```

В рамках одного запуска активна ровно одна сессия. Переключение на другую сессию (`/session`, `Ctrl+P`), каталог (`/folder`) или сервер (`/server`) выполняется явно.

## Конфигурация (`~/.config/chamber/config.yaml`, mode `0600`)

```yaml
default_server: homechamber

servers:
  homechamber:
    url: https://homechamber.example.com      # Опционально, если задан signaling_url
    token_env: HOMECHAMBER_TOKEN              # Или token / token_file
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

Навигационные recents (`lastServer`, `lastDir`, `lastSessionId`, `recentDirs`) хранятся отдельно в `~/.local/state/chamber/state.json`.

## WebRTC и Zero-Trust Rendezvous (`go-chamber signal`)

1. **Direct HTTP signaling (`POST /api/remote/rtc`)**: клиент делает один аутентифицированный HTTPS-запрос SDP offer → answer, после чего весь трафик (`/api/*` по DataChannel `chamber-api-v1` и события по `chamber-events-v1`) идёт напрямую P2P по UDP/DTLS/SCTP, минуя нестабильный HTTP-туннель.
2. **External Zero-Trust Rendezvous**: если HTTPS-туннель до `homechamber` нестабилен или недоступен совсем, можно поднять минимальный stateless-брокер на любом публичном хосте:
   ```bash
   go-chamber signal -addr :8787
   ```
   И указать `-rtc-signaling-url https://signal.example.com` (или в `PUT /api/settings/webrtc` → `signalingUrl`) на сервере `go-chamber serve` и `signaling_url` в конфиге `chamber`.
   - Брокер видит только непрозрачный `roomID = HMAC-SHA256(secret, "chamber-rtc-room-v1")` и зашифрованный `AES-256-GCM` SDP (ключ `HKDF-SHA256`), никогда не получая токен или ICE-реквизиты.
   - При пустом `url` и заданном `signaling_url` клиент подключается напрямую по WebRTC вообще без публичного HTTP-доступа к `homechamber`.

## Горячие клавиши и slash-команды

- **Навигация пикеров**: `↑/↓`/`j/k` перемещение, `Enter` открыть/войти, `Space`/`o` открыть текущую папку, `g` ввести путь, `h` скрытые папки, `s` сменить сервер, `n` новая сессия, `/` фильтр.
- **Чат**: `Enter` отправить (или **steer**, если ход идёт), `Alt+Enter`/`Ctrl+J` перенос строки, `Esc` остановить ход (`interrupt`), `Ctrl+O` раскрыть/свернуть все tool calls, reasoning и diffs, `PgUp`/`PgDn` прокрутка (наверху автоматически подгружается более ранняя история), `Ctrl+P` сменить сессию, `Ctrl+Q` выход.
- **Запросы агента (`permission` / `question` / `elicitation`)**: `[a]` Allow, `[s]` Allow for session, `[d]` Deny, `[r]` Deny с комментарием, `[v]` показать payload; для вопросов `↑/↓`, `Space` (multi-select), `Enter`.
- **Slash-команды**: `/server`, `/folder`, `/session`, `/new`, `/fork`, `/model`, `/mode`, `/transport`, `/reconnect`, `/expand`, `/collapse`, `/copy`, `/help`, `/quit` + `@file` и серверные `/commands` с автодополнением.
