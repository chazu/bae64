# bae64 MVP, Go edition

Two binaries: **bae64-server** (the central brain — runs the agent, the registry, the outbox sink) and **bae64d** (per-device gateway daemon — runs on every machine the user touches). Apps register with their local bae64d; bae64d aggregates up to bae64-server.

## Transport: HTTP + SSE over tsnet

tsnet (Tailscale's embeddable library) gives every daemon a stable identity, mTLS-equivalent auth, and NAT traversal — once that's solved, MQTT/NATS lose most of their value-add. No external broker process to run.

Every daemon calls `tsnet.Server` with a unique hostname, joins the tailnet, gets a stable `*.ts.net` name. Use `WhoIs` on incoming connections to identify the calling device by its tailnet identity. ACLs restrict which devices can reach the server's HTTP endpoint and vice versa.

### Direction-by-direction

- **Device → server (events, presence, heartbeat):** plain `POST` on every change plus a 30s heartbeat. **Not SSE** — SSE is server→client by definition; using it in this direction means inverting roles or doing a long-lived chunked POST, which buys nothing over event-driven posts for sparse, episodic updates. Endpoints: `POST /presence`, `POST /heartbeat`, `POST /events`, `POST /capabilities`.
- **Server → device (commands):** `POST /cmd` to bae64d's HTTP endpoint, which routes to a built-in handler or to a registered app over local IPC. Synchronous request/response; the response body carries the result for `call`/`download` kinds, or a chunked stream for `stream` kinds.
- **Server → subscribers (agent, future UI dashboard):** SSE fan-out. Multiple consumers want to watch the same live stream of presence/event updates; SSE's one-way server-push semantics fit exactly. Endpoint: `GET /subscribe?topics=presence,events`.
- **Server → chat client (CLI today, Telegram-style adapters later):** SSE on `POST /chat`. The agent's response is a multi-event stream (`text_chunk`, `tool_use`, `tool_result`, `done`) and SSE's typed-event framing is the right shape.

### Why SSE for the two server→client cases (and not WebSockets)

SSE is one-way HTTP with built-in reconnection semantics, no special framing, debuggable with `curl`, and browser-native via `EventSource`. We never need bidirectional on these channels — the client says "subscribe" or "chat," the server pushes. WebSockets add bidirectional capability we don't use plus a heavier protocol stack. NDJSON over chunked HTTP would be functionally equivalent to SSE; we pick SSE for the named-event-type convention we want anyway.

The one SSE caveat (proxy buffering) doesn't apply here — tsnet is a direct connection between known peers, no intermediate proxies.

Reach for embedded MQTT (`mochi-mqtt`) only if device↔device traffic without going through the server becomes a real need. It won't in MVP.

## Authorization: biscuit tokens, from day one

bae64-server issues a biscuit per (device, app) declaring `{device_id, app_id, capabilities: [...], expiry}`. bae64d verifies on every incoming command before executing or forwarding. Apps that forward requests upward attenuate their token to scope the request.

Biscuit's attenuation model is the thing you actually want here — skip JWT. Use `biscuit-auth/biscuit-go`. Private keys live in the OS keychain or a sealed file at `0600`; never in TOML.

Milestone-1 token policy can be trivial (single root grant), but the verification middleware exists from the first commit so retrofit cost is zero.

### Biscuit Datalog vocabulary

Biscuit tokens carry **facts** in a small Datalog dialect; the verifier runs **checks** and **policies** against them. Pinning the vocabulary now prevents downstream "what does the token actually say" debates.

**Facts in a minted token:**

```
device("desktop-1");
app("spotify");
capability("spotify.play_track");
capability("bae64.notify");
expires_at(2026-06-01T00:00:00Z);
```

**Checks bae64d runs on incoming `POST /cmd`:**

```
check if device($d), $d == "<local-device-id>";
check if capability($c), $c == "<requested-capability>";
check if expires_at($t), $t > now();
```

**Attenuation rule (enforced by biscuit's append-only block model):** a forwarder can add more restrictive facts/checks (narrowing capability set, shortening expiry) but cannot widen. Apps forwarding requests upward append a block restricting `capability` to whatever subset the forwarded request actually needs.

**Policies live at the verifier**, not in the token: bae64-server's policy says "deny unless the token's device matches a known enrolled device," etc. Keep the policy file in `internal/auth/policy.datalog` so it's reviewable as a unit.

## Identity model

- **Device identity** = tailnet identity, established by tsnet, surfaced via `WhoIs`. No separate cert management.
- **App identity** = local-only, registered with bae64d on startup, scoped via biscuit attenuation when forwarding upward.
- **User identity** = implicit. Single-user system for MVP.

## Capabilities: the core abstraction

A capability is a named, schema-described action a device can perform. The agent picks capabilities by name, fills in args matching the schema, and dispatches.

### Naming

`namespace.cap_name`. Built-ins live under `bae64.*`; apps choose their own namespace at registration (typically the app id).

Examples:
- `bae64.open_url`
- `bae64.notify`
- `bae64.clipboard_set`
- `bae64.tts_speak`
- `bae64.reveal_file`
- `spotify.play_track`
- `obsidian.create_note`

### Manifest

Each capability declares:

```json
{
  "name": "spotify.play_track",
  "description": "Play a track on the active Spotify client.",
  "kind": "call",
  "args_schema": { "...JSON Schema..." },
  "result_schema": { "...JSON Schema..." }
}
```

### Kinds

The `kind` field describes the *transport shape*, not the permission boundary (biscuits don't care about kind):

| kind       | request                              | response                              | example                     |
|------------|--------------------------------------|---------------------------------------|-----------------------------|
| `call`     | JSON args                            | JSON result                           | `bae64.open_url`            |
| `upload`   | JSON args + raw bytes in body        | JSON result                           | `bae64.receive_file`        |
| `download` | JSON args                            | raw bytes streamed back               | `bae64.capture_screenshot`  |
| `stream`   | JSON args                            | chunked / SSE stream out              | `bae64.tts_speak`, `tail_log` |
| `bidi`     | JSON args establish session          | WebSocket bidirectional               | live mic capture (deferred) |

JSON args describe the *call*; the HTTP body carries the *data*. For durable large transfers, args can carry a `{blob_ref: "sha256:..."}` and the receiver pulls the blob through the outbox mechanism instead of streaming inline. Inline for ephemeral (audio, screenshots), blob-ref for durable.

`bidi` is reserved — don't build it in v1.

### Built-in capabilities (shipped in bae64d)

Day-one set:
- `bae64.open_url(url)` — open in default browser.
- `bae64.notify(title, body, urgency?)` — system notification.
- `bae64.clipboard_set(text)` / `bae64.clipboard_get()`.
- `bae64.reveal_file(path)` — show in Finder/Explorer/file manager.
- `bae64.capture_screenshot()` — `download` kind.

Each capability has platform-specific impls behind an `internal/builtin/<capability>` interface, with `_darwin.go` / `_linux.go` / `_windows.go` files. Build tags keep the per-OS code paths clean.

Deferred (post-MVP): `bae64.tts_speak` lives on the bae64d side eventually but isn't in the day-one set.

### App-registered capabilities

Apps register on startup with bae64d over a local IPC socket:

```
POST <local-bae64d>/register
{ "app_id": "spotify", "capabilities": [ ...manifest... ] }
```

**Local transport is platform-specific.** Windows 10+ supports AF_UNIX, but to keep the install/run story uniform across all three OSes, bae64d listens on `127.0.0.1:<port>` where the port is written to a state file (`<config-dir>/bae64/local.port`) on startup along with a per-boot shared secret apps include in a header. Loopback-only + secret keeps it scoped to processes on the same machine without OS-specific socket plumbing. (If a unix-socket purist insists later, swap in `net.Listen("unix", ...)` on Darwin/Linux behind a build tag — the HTTP shape doesn't change.)

Registration is **ephemeral** — apps re-register on bae64d restart. bae64d treats the device's capability list as heartbeat-driven; bae64-server does the same for the fleet view. Stale capabilities pointing at dead apps are not a thing.

bae64d forwards the aggregated list to bae64-server, which keeps a per-device capability map in memory (snapshotted to disk for restart-survivability, but authoritative source is the live daemons).

## Request envelope

Every command and event flows through one structure, defined once in `proto/`:

```
{
  request_id:        string,    // uuid, generated by sender
  parent_request_id: string?,   // nullable — set when one request causes another (agent → app → device chain)
  origin_device:     string,    // device the user's intent originated on (may be empty for non-device channels)
  target_device:     string,    // device the command is dispatched to
  capability:        string,    // namespaced, e.g. "bae64.notify"
  args:              object,    // matches the capability's args_schema
  deadline:          timestamp  // request expires after this
}
```

Biscuit token rides in the `Authorization: Biscuit <token>` header, not in the body. `parent_request_id` gives a free trace tree for agent→app→device chains.

## Routing: origin-by-default, presence-on-request

The agent runs on bae64-server. Every command it issues carries an `origin_device` field — the device the user's query came from. **Default routing: respond on origin.** Presence telemetry (which device the user is currently active on) is consulted only when intent overrides the default — "do X and open it on machine Y," "play this on the kitchen speakers."

Routing logic lives in `internal/router` as one function for now. Capability + presence intersection is small enough to inline; it'll grow into the obvious place later.

## Chat surface and channel adapters

There are two distinct kinds of "app" in this system, and they live in different places:

- **Device apps** register with **bae64d**, expose capabilities the agent can call. They produce *actions*. (Spotify client, note-taker, file indexer.)
- **Channel adapters** register with **bae64-server**, expose ways the user talks to the agent. They produce *user input* and consume *agent output*. (CLI, Telegram, Slack, web UI.)

Channel adapters do not declare capabilities. They normalize inbound messages to a common shape:

```
{ message, channel, channel_user, origin_device?, origin_hint? }
```

and route the agent's outbound response back through the same channel by default. Routing to a specific device (instead of replying in-channel) is an explicit user intent — same presence-override path used elsewhere.

### MVP chat surface

A `bae64` CLI binary (third binary in `cmd/bae64/`). `bae64 chat "..."` POSTs to bae64-server's `/chat` endpoint over tsnet, streams the agent's response back via SSE. `origin_device` is auto-populated from the local daemon's tailnet identity. The CLI is the first channel adapter and stays useful indefinitely as the curl-friendly debug surface.

### Post-MVP channel adapters

Telegram, Slack, Discord, web UI: each is a process living on or beside bae64-server (not on devices) that owns its protocol's quirks. They're not in MVP scope, but the **`/chat` endpoint contract** and the **normalized inbound message shape** must be designed so adapters can be added without reshaping the agent's input surface. Land those in M3 even though only the CLI uses them.

## Presence telemetry

bae64d itself is the presence beacon — no separate "focus tracker app." It emits:

```json
{ "device_id": "desktop-1", "active": true, "idle_seconds": 12, "ts": "..." }
```

over SSE to bae64-server. "Active" means: this is the foreground machine for the user (not idle, has input recently). Implementation is platform-specific behind `internal/presence` — macOS uses `IOKit`/`CGEventSourceSecondsSinceLastEventType`, Linux varies by compositor (Wayland vs X11), Windows has `GetLastInputInfo`. Plan for swappable platform impls from the start.

## Filesystem layout (cross-platform)

Use `os.UserConfigDir()` and `os.UserCacheDir()` rather than hardcoded `~/.bae64`:

| platform | config root                                  | data/cache root                              |
|----------|----------------------------------------------|----------------------------------------------|
| macOS    | `~/Library/Application Support/bae64/`       | `~/Library/Caches/bae64/`                    |
| Linux    | `$XDG_CONFIG_HOME/bae64/` (`~/.config/bae64`)| `$XDG_DATA_HOME/bae64/` (`~/.local/share/bae64`) |
| Windows  | `%AppData%\bae64\`                           | `%LocalAppData%\bae64\`                      |

Config files (`daemon.toml`, `apps.toml`) under config root. SQLite databases and blobs under data root. The `~/.bae64/...` paths in earlier sections are shorthand — the real lookup goes through `os.UserConfigDir()` / `os.UserCacheDir()`.

## Per-app data: SQLite + outbox

Each app gets `<data-root>/apps/<app_id>.db` owned by bae64d. Apps write through the daemon's local HTTP/unix-socket API; daemon writes to SQLite plus an outbox table in the same transaction. A background goroutine ships outbox rows to bae64-server over HTTPS and marks them shipped.

Boring, debuggable, exactly-once-with-effort, defers the cr-sqlite/Automerge decision. `modernc.org/sqlite` (pure-Go) unless you need extensions, in which case `mattn/go-sqlite3`.

## Per-app blobs: filesystem + content-addressed

`<data-root>/apps/<app_id>/blobs/<sha256>`. Outbox rows reference blob hashes; bae64-server pulls over HTTP if missing. Same pattern serves the `blob_ref` field in capability args.

## Config: TOML, opinionated layout

Two files per device:
- `daemon.toml` — tailnet name, server address, log level, paths. Operator-managed.
- `apps.toml` — registered apps with their capability scopes. Populated by the daemon as apps register; readable but not hand-edited.

Secrets stay out of TOML. Use `pelletier/go-toml/v2`.

## Project layout

```
bae64/
  cmd/
    bae64d/         # per-device daemon
    bae64-server/   # central brain: agent + registry + outbox sink
    bae64/          # user-facing CLI: `bae64 chat`, debug commands, first channel adapter
  internal/
    transport/      # tsnet wrapper, http handlers, SSE plumbing
    auth/           # biscuit issuance + verification
    store/          # sqlite + outbox
    capability/     # registry, manifest types, kind dispatch
    builtin/        # built-in capability impls (per-platform)
    presence/       # platform-specific active/idle detection
    router/         # capability + presence + origin routing
    config/         # toml loading
  proto/            # shared types: commands, events, manifests, biscuit facts
```

Single repo, two binaries, shared internal packages.

## Milestones

### M1 — fleet skeleton with auth from day one

- bae64d joins tailnet, registers with bae64-server, sends heartbeats.
- Biscuit verification middleware in place; trivial single-root-token policy.
- bae64d exposes `POST /cmd` running `bae64.open_url` and `bae64.notify` as built-ins.
- bae64-server can list devices and dispatch commands by capability.
- Origin-device field plumbed through the request envelope.
- `curl` end-to-end: human operator can dispatch any command the agent eventually will.

### M2 — presence + outbox + first real capability set

- bae64d emits presence telemetry over SSE.
- SQLite + outbox path live; bae64-server consumes presence into a fleet view.
- Built-in capability set fleshed out (clipboard, reveal_file, screenshot).
- Biscuit attenuation working for forwarded requests.

### M3 — agent + app registration

- App registration over local unix socket; manifests forwarded up.
- Capability schema validation at the daemon edge.
- Agent process on bae64-server reads device state + capability map and dispatches commands via the same HTTP endpoints a human would use.
- One real third-party app (TBD — maybe a music client or note-taker) proves the registration path.

The "agent talks to fleet" path is identical to "human curl talks to fleet." Everything the agent can do is curl-testable.

## Consciously deferred

cr-sqlite, NATS, Iroh, gossip protocols, multi-tenancy, browser/mobile clients, push notifications, `bidi` capability kind, embedded MQTT broker, `bae64.tts_speak` and other audio-out capabilities, daemon-as-OS-service install (launchd/systemd/Windows Service). Re-evaluate after a month of running M3.
