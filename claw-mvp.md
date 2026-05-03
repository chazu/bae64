# claw MVP, Go edition

## Transport: HTTP, not MQTT

With tsnet you already have mTLS-equivalent auth, NAT traversal, and identity per device — MQTT's value-add over plain HTTP collapses once the network layer is solved. HTTP gives you boring debuggability (curl, tcpdump, standard middleware), no broker to run, and request/response is the natural shape for command actuation anyway. Use Server-Sent Events for the device→assistant event stream (simpler than WebSockets, one-way fits the use case). Reach for MQTT only if you find yourself wanting fan-out pub/sub across many devices, which won't happen in the MVP.

## Identity: tsnet does the heavy lifting

Each daemon calls `tsnet.Server` with a unique hostname, joins your tailnet, gets a stable Tailscale IP and a `*.ts.net` name. Use Tailscale ACLs to restrict which devices can reach the mothership's HTTP endpoint and vice versa. Use `WhoIs` on incoming connections to identify the calling device by its tailnet identity — no separate cert management, no token bootstrapping problem.

## Authorization: biscuit tokens

Mothership issues a biscuit per app declaring `{device, app, allowed_actions, expiry}`. Daemon verifies on every command before executing. Apps that forward requests *up* attenuate their own token to scope the request. Go bindings exist (`biscuit-auth/biscuit-go`) and they're actively maintained. Skip JWT — biscuit's attenuation model is the thing you actually want here and you'll be glad you started with it.

## Per-app data: SQLite + outbox table

Each app gets `~/.claw/apps/<app_id>.db` owned by the daemon. Apps write through a local HTTP/unix-socket API the daemon exposes; daemon writes to SQLite plus an outbox table in the same transaction. A background goroutine ships outbox rows to the mothership over HTTPS and marks them shipped. This is boring, debuggable, gives you exactly-once-with-effort semantics, and defers the cr-sqlite/Automerge decision until you actually have a use case that needs CRDT merging. `mattn/go-sqlite3` if you want extension support later, `modernc.org/sqlite` if you want pure-Go and don't need extensions.

## Per-app blobs (if needed): filesystem + content-addressed paths

`~/.claw/apps/<app_id>/blobs/<sha256>`. Sync via the same outbox mechanism — outbox row references a blob hash, mothership pulls it over HTTP if it doesn't have it. Don't reach for object storage until you have a reason.

## Config: TOML, yes, but be opinionated about layout

Two files per device: `daemon.toml` (tailnet name, mothership address, log level, paths, etc. — operator-managed) and `apps.toml` (registered apps with their capability scopes, populated by the daemon as apps register). Keep secrets out of TOML; biscuit private keys live in the OS keychain or a sealed file with `0600`. Use `pelletier/go-toml/v2` — `BurntSushi/toml` is fine but v2 of pelletier has the better API.

## Capability registry: a single JSON file at the mothership

`capabilities.json` mapping `app_id → [actions]`. When an app first registers, it publishes its capability manifest; mothership writes it to the registry; assistant reads from it. Don't build a registry service yet — a flat file with atomic writes is enough until you have more than a dozen apps.

## Project layout

```
claw/
  cmd/
    clawd/        # daemon (runs on every device)
    clawmother/   # assistant + registry + outbox sink
  internal/
    transport/    # tsnet wrapper, http handlers
    auth/         # biscuit issuance + verification
    store/        # sqlite + outbox
    capability/   # registry, manifest types
    config/       # toml loading
  proto/          # shared types (commands, events, manifests)
```

Single repo, two binaries, shared internal packages. Resist splitting into multiple repos until something actually pulls them apart.

## The first three milestones, in order

1. `clawd` joins tailnet, registers itself with `clawmother`, sends heartbeats, exposes a `POST /cmd` endpoint that runs `echo` for now. `clawmother` can list devices and dispatch echo commands. No biscuit yet — just trust tailnet identity.
2. Add biscuit. Add the SQLite + outbox path. Build one real app (the focus-tracking taskbar thing) that registers, posts focus events through the daemon, and the mothership consumes them.
3. Wire the assistant. The assistant is a process on the mothership that reads device state from the registry + outbox-derived view, and dispatches commands by calling the same HTTP endpoints `clawmother` uses. The "assistant talks to fleet" path is identical to the "human operator talks to fleet" path, which means you can curl-test everything the assistant can do.

## Consciously deferred

cr-sqlite, NATS, Iroh, gossip protocols, anything resembling moor, multi-tenancy, browser/mobile clients, push notifications. All of these have legitimate use cases later; none of them belong in the MVP. The HTTP-over-tsnet version will tell you which ones you actually need within a month of running it.
