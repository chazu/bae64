# M3 — Agent + app registration + CLI

**Goal:** A user types `bae64 chat "open my notes app on my desktop"` from any machine, the agent on bae64-server picks the right capability and target device, dispatches it, and the user sees a streamed response. Third-party apps can register capabilities with bae64d and have them surface in the agent's tool set.

**Definition of done:** The CLI works as a chat client. One real third-party app registers, exposes a capability, and is callable through the agent. Channel-adapter contract is documented and the CLI is its first implementation.

---

## Pre-work decisions

- **Agent runtime:** Anthropic SDK (`github.com/anthropics/anthropic-sdk-go`). Model: `claude-sonnet-4-6` (cheapest viable; bump to Opus if reasoning quality is short). Prompt caching on the system prompt and capability manifest — it's stable across turns and big.
- **JSON Schema validator:** `github.com/santhosh-tekuri/jsonschema/v6`, draft 2020-12.
- **CLI framework:** `github.com/spf13/cobra` if we want subcommands, otherwise stdlib `flag`. Default to stdlib until the third subcommand appears.
- **Local IPC port:** ephemeral, written to `<state-dir>/local.port`.
- **Per-boot shared secret:** 32 random bytes, base64'd, written to `<state-dir>/local.secret` (mode 0600), regenerated on every bae64d start.

## New packages

```
cmd/
  bae64/main.go        # user-facing CLI

internal/
  capability/
    manifest.go        # CapabilityManifest, AppManifest types
    registry.go        # daemon-local capability registry (built-in + app-registered)
    schema.go          # jsonschema validation wrapper
  ipc/
    listener.go        # loopback TCP listener with shared-secret auth
    client.go          # sdk surface for apps (used by the third-party app in T3.7)
  agent/
    agent.go           # main loop: input → tool selection → dispatch → response
    tools.go           # converts capability manifests to Anthropic tool schemas
    prompt.go          # system prompt construction
  channel/
    channel.go         # ChannelAdapter interface + inbound/outbound message shapes
    cli.go             # CLI adapter wired into /chat endpoint
  server/
    chat.go            # POST /chat handler, SSE streaming
    capabilities.go    # capability map aggregation across devices
```

## Tasks

### T3.1 — capability manifest types

`internal/capability/manifest.go`:

```go
type CapabilityKind string
const (
    KindCall     CapabilityKind = "call"
    KindUpload   CapabilityKind = "upload"
    KindDownload CapabilityKind = "download"
    KindStream   CapabilityKind = "stream"
)

type CapabilityManifest struct {
    Name         string          `json:"name"`         // "spotify.play_track"
    Description  string          `json:"description"`
    Kind         CapabilityKind  `json:"kind"`
    ArgsSchema   json.RawMessage `json:"args_schema"`   // JSON Schema 2020-12
    ResultSchema json.RawMessage `json:"result_schema,omitempty"`
}

type AppManifest struct {
    AppID        string               `json:"app_id"`
    Capabilities []CapabilityManifest `json:"capabilities"`
}
```

Built-in capabilities get manifests too — converted from their `Args` types via `jsonschema/reflect`. Wire this in `internal/builtin/builtin.go` so the registry treats built-ins and app caps uniformly.

### T3.2 — daemon-local IPC

`internal/ipc/listener.go`: bae64d listens on `127.0.0.1:0` (kernel-assigned port). Writes port to `<state-dir>/local.port` and per-boot secret to `<state-dir>/local.secret`.

Endpoints:

- `POST /register` — body is `AppManifest`. Header `X-Bae64-Secret` must match the boot secret. Adds capabilities to the daemon's registry. Returns `{ok: true, app_token: <biscuit attenuated to this app's scope>}` for upward-forwarding use.
- `POST /event` — body is `{capability, payload}`. App writes events that should ship up; daemon enqueues to outbox.
- `POST /sql/exec`, `POST /sql/query` — apps' read/write into their owned DB. (Skip until an app actually needs it; not blocking M3 acceptance.)
- `POST /forward` — app dispatches a command upward (asks the agent to do something, attenuated by the app's biscuit). Powerful — gate behind a capability flag in the manifest (`can_forward: true`).

Apps connect via the contents of `local.port` + `local.secret`. Document the lookup pattern: read both files at startup, treat any IO error as "daemon not running" and exit.

### T3.3 — capability registry + schema validation

`internal/capability/registry.go`:

```go
type Registry struct {
    mu        sync.RWMutex
    caps      map[string]Entry  // keyed by namespaced name
}
type Entry struct {
    Manifest CapabilityManifest
    Source   Source  // Builtin | App(appID)
    Validate func(args json.RawMessage) error
    Run      func(ctx, args, body) (Result, error)  // signature varies by kind
}
```

App-registered capabilities go through the daemon's IPC layer to reach the app process; built-ins run in-process. The registry hides the difference from the dispatch path.

`internal/capability/schema.go`: wraps `santhosh-tekuri/jsonschema` to compile each capability's `ArgsSchema` once at registration, validate at dispatch. Validation failure → 400 with the schema error.

### T3.4 — server-side capability map

`internal/server/capabilities.go`: bae64d reports its full registry to bae64-server on registration and on every change (app register/unregister). Server holds:

```go
map[deviceID][]CapabilityManifest
```

with the same heartbeat-driven ephemerality as the device registry. Survives restart via snapshot, but daemons re-publish on (re)connection.

New endpoint: `POST /capabilities` (daemon→server, biscuit-gated). And `GET /capabilities` (operator/agent-facing) returning the fleet view.

### T3.5 — agent

`internal/agent/agent.go`:

```go
type Agent struct {
    client    *anthropic.Client
    devices   DeviceView
    caps      CapabilityView
    presence  *router.PresenceView
    dispatch  Dispatcher  // posts to /dispatch internally
}

func (a *Agent) Run(ctx, in InboundMessage, out chan<- OutboundChunk) error { ... }
```

Loop:

1. Build system prompt: who you are + current fleet state (devices online, presence) + behavior rules (default to origin device, override on user request).
2. Build tool list from capability manifests across the fleet, namespaced by device: tool name `<device>__<capability>` so the model picks both at once. Use prompt caching on system + tool definitions (they're stable across turns within a session).
3. Send user message, stream completion. On `tool_use` blocks, dispatch to the corresponding device + capability; feed result back as `tool_result`. Loop until model returns end_turn.
4. Stream text chunks to `out` as SSE events.

`internal/agent/prompt.go` keeps the system prompt template. Keep it short — the tool list and presence state already convey most of what the model needs.

### T3.6 — chat surface

`internal/server/chat.go`: `POST /chat` accepts:

```json
{
  "message": "...",
  "channel": "cli",
  "channel_user": "<tailnet identity>",
  "origin_device": "..."
}
```

Returns SSE stream of `{type: "text" | "tool_use" | "tool_result" | "done", ...}` events. Auth: biscuit token (CLI gets one at first run, stored under `<config-dir>/bae64/cli-token`).

`internal/channel/channel.go`: defines the `ChannelAdapter` interface even though only CLI implements it in M3. Future Telegram/Slack adapters slot in here:

```go
type Adapter interface {
    Name() string                              // "cli", "telegram", ...
    Inbound() <-chan InboundMessage
    SendOutbound(channelUser string, chunks <-chan OutboundChunk) error
}
```

The CLI adapter is just the `/chat` endpoint with HTTP-streaming as its outbound transport — there's no in-process adapter for CLI per se. Documenting the interface establishes the shape for what comes next.

### T3.7 — `bae64` CLI

`cmd/bae64/main.go`. Subcommands:

- `bae64 chat "<message>"` — primary use case. POSTs to `/chat`, prints streamed response. Multi-line input via stdin if `<message>` is `-`.
- `bae64 devices` — `GET /devices`, pretty-prints.
- `bae64 capabilities` — `GET /capabilities`, pretty-prints by device.

First run: enrolls itself similarly to bae64d (tsnet identity → server mints CLI token). Token at `<config-dir>/bae64/cli-token`.

### T3.8 — proof-of-life third-party app

Build one small app to prove the registration path. Candidate: **`bae64-app-shell`** — registers `shell.run({command, args[]})` capability that runs a whitelisted command. Lives in its own subdir under `cmd/bae64-app-shell/`. Demonstrates:

- Registering a manifest with bae64d.
- Receiving a dispatch.
- Returning a result.
- Surviving daemon restart (re-registers on its own restart loop).

Whitelist is hardcoded for safety: `git`, `ls`, `cat`. If we want it actually useful, that's post-MVP.

### T3.9 — wire it together

End-to-end:

1. `bae64-server` running.
2. `bae64d` on at least two machines.
3. `bae64-app-shell` running on one machine, registered.
4. From a third machine: `bae64 chat "run 'git log -5' on desktop-1 and tell me what's changed"`.
5. Agent picks `desktop-1__shell.run`, dispatches, gets stdout, summarizes.

Document this in `README.md` as the canonical demo.

---

## Out of scope for M3

- Telegram/Slack/Discord adapters (post-MVP — but the interface is in place).
- `bidi` capability kind.
- Outbox-derived materialized views for the agent's state. (Agent reads live state from registry + presence in M3; outbox is for app data, not agent context.)
- Multi-user / per-user routing. Single-user system.
- Rate limiting on agent calls.
- Persistent chat history.

## Acceptance criteria

- [ ] Demo from T3.9 works end-to-end on at least two OSes.
- [ ] Adding a new capability to `bae64-app-shell` requires no changes to bae64d, bae64-server, or the agent code — only an updated manifest at registration time.
- [ ] Agent correctly defaults to origin device, and correctly routes to a different device when the user says so.
- [ ] CLI's `chat` works from any device that has bae64d enrolled.
- [ ] Killing bae64d removes its capabilities from the agent's tool list within one heartbeat cycle.

## Risks / things to watch

- **Tool schema bloat.** With ~5 built-ins × 3 devices + a few app caps, the tool list given to the model is already 20+ entries. Stay under Anthropic's tool count comfort zone; if it climbs past ~50, consider per-device filtering by capability namespace before sending.
- **Prompt caching invalidation on presence change.** Presence updates frequently — don't put it in the cached prefix. Cache: system prompt + tool definitions (stable). Don't cache: presence state, current message (varies every turn).
- **Tool name uniqueness.** `<device>__<capability>` is fine until device names contain weird characters. Sanitize device IDs for tool name use; keep raw IDs for dispatch.
- **Local IPC secret leakage.** A local attacker who can read the user's home dir gets full daemon control. Mode 0600 is necessary but not sufficient — document the threat model and don't hand out app tokens that can `forward` without explicit operator consent.
- **App crash loops.** If an app keeps registering and dying, the daemon's registry churns. Add a per-app exponential backoff on accepting registrations (only matters if observed).
- **Anthropic streaming + SSE bridging.** The agent's tool-use loop is multi-turn and not a single linear stream. The SSE protocol to the CLI needs explicit event types (`text_chunk`, `tool_use`, `tool_result`, `turn_done`, `done`) — design this before coding the chat handler.
