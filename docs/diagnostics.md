# Diagnostics

Open **Diagnostics** in the top bar or `/diagnostics`. HTTP and WebSocket
probes run every two seconds while this page is open. Pause stops both probes;
Reset browser samples clears local counters, preserving outstanding terminal
writes until their processing callbacks finish. Server counters continue
from server startup. Download report exports a JSON snapshot without message
text, shell contents or authentication tokens.

Use an agent or terminal, then return to this page to inspect its measurements.
Each timing retains the latest 120 samples and shows median, p95 and maximum.
Browser counters belong to this tab and are lost on reload.

- HTTP round trip includes obtaining the server snapshot. WebSocket round trip
  measures an echo on a separate connection to the same server.
- WebRTC round trip echoes over the active terminal DataChannel, including any
  ordered output queued before the echo. The terminal table identifies the
  selected connection as direct or TURN relay and shows its candidate protocol.
- Agent batch wait measures the first queued event to application of its batch.
  Chat update measures a live store update to React's mounted-chat commit.
  Neither measures CLI startup or model response time.
- Terminal processing ends at xterm's write callback, before screen painting.
  Browser pending bytes await that callback. Server queued chunks await delivery
  to WebSocket clients and are summed across attached clients.
- Persistence timings cover event-log Append calls. Hub lock wait can reveal
  contention with persistence and other hub operations. Long tasks and browser
  scheduling delay help identify a busy browser; hidden-tab intervals are skipped.

Compare these measurements before changing transports. High echo latency points
to network or scheduling; fast echoes with slow chat updates or terminal processing
point to work in the browser. Lag disconnects indicate clients falling behind
server output. Measurements are observational and do not execute extra agent
requests or terminal commands.

The WebRTC attempt column retains the last negotiation stage and failure category,
including an HTTP status when signaling fails. Reports also include elapsed time,
ICE/connection states, numeric ICE error codes and counts of local and remote
`host`, `srflx` and `relay` candidates. No addresses or error text are exported.
V2 gives browser gathering up to eight seconds, answer signaling up to fifteen
seconds, and ICE/DataChannel establishment a separate twenty-second budget.
The server permits forty seconds of initial ICE checking and bounds unopened
peers to forty-five seconds. WebSocket stays interactive during negotiation.
Legacy v1 retains its four-second browser gathering budget. At the gathering
limit, signaling sends candidates already available rather than waiting
indefinitely for every interface/STUN request.
A `gathering` timeout means the browser never reached offer signaling; a
`connecting` failure means an answer was obtained but the channel did not open.
Only host candidates may work on a shared LAN but often cannot cross NAT.
Reload the page to start a fresh attempt after changing the network or ICE config.
Reset browser samples preserves the last attempt so the fallback reason is not lost.
V2 reports also count candidate pairs and ICE check requests/responses in both
directions. Zero successful pairs with no replies points to an unreachable
direct path; a successful pair with unopened channels calls for investigating
DTLS/SCTP instead. These counters do not include addresses or packet contents.
The authenticated server report includes `server.rtc` with matching check
counters and connection/ICE states. Up to 64 closed terminal attempts are
retained so a browser timeout can be compared with the server's last result.
Native Pion stats are filtered; candidate addresses and credentials are absent.

## Direct terminal connections

The terminal WebSocket negotiates `permessage-deflate` without context takeover.
Output messages of at least 512 bytes, including scrollback, are compressed when the
browser supports it. Small server messages remain uncompressed; keyboard input
is sent immediately and browser-side compression is controlled by the browser.
Clients without compression support keep the same binary protocol. Browser
received-byte counters measure decompressed terminal bytes, not network traffic.
Compression reduces transfer volume during large output, but does not remove
network round-trip latency for individual keystrokes.

Terminals open immediately through WebSocket. If enabled on the server, they
attempt an encrypted, reliable, ordered WebRTC DataChannel. HTTPS carries authenticated offer/answer signaling;
terminal bytes then use the selected ICE path. A direct connection bypasses
the HTTP proxy and reverse TCP tunnel. A failed attempt leaves WebSocket active;
a lost peer restores WebSocket and replays scrollback. The switch replays the
screen once, so input is briefly held while terminal queries in replay are
processed. Inputs already sent are never retried, to avoid executing commands twice.

WebRTC needs a secure browser context (HTTPS or localhost) and reachable UDP.
WebRTC is off by default. Open **Settings → Terminal & keyboard → WebRTC** to
configure it. The settings apply to the server and are saved in its database.
The ICE servers and server network interface are both empty by default. With
WebRTC enabled, leaving ICE servers empty uses only host candidates. STUN
helps discover addresses without relaying data. Symmetric NAT or blocked UDP
may require TURN; without a reachable path the terminal uses WebSocket.

The ICE servers field accepts a JSON array:

```json
[{"urls":["stun:stun.example.org:3478"]},
 {"urls":["turn:turn.example.org:3478"],"username":"user","credential":"password"}]
```

TURN credentials are stored in the local database and shared with the
authenticated browser for negotiation. Diagnostic exports contain neither
credentials, SDP nor candidate addresses.
Only the terminal stream uses this transport; chat event delivery stays on its
existing server connection. Actual latency improvement depends on the selected
network route; compare WebRTC RTT with WebSocket RTT on Diagnostics.

On a split-VPN or multihomed server, STUN discovery and peer UDP may follow
different routes. Set **Server network interface** (for example, `en12`) to pin
RTC UDP sockets and candidate gathering to that interface. On macOS this sets IP_BOUND_IF/IPV6_BOUND_IF;
on Linux it uses SO_BINDTODEVICE (which may require network capabilities).
An unavailable interface fails RTC signaling and leaves WebSocket usable.
The default empty setting follows OS routing. Choose the physical interface
for a direct path; this setting applies only to WebRTC UDP sockets.

Disabling WebRTC disconnects existing peers; terminals fall back to WebSocket.
ICE server and interface edits apply to new peers. When upgrading a launch
configuration, remove `-rtc-ice`, `-rtc-interface` and `GO_CHAMBER_ICE_SERVERS`
and enter the desired values in Settings.
