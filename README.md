# bae64

Personal-fleet daemon and central brain. Two binaries:

- **bae64-server** — runs on one machine; mints biscuit tokens, tracks devices, aggregates presence, runs the agent, dispatches commands.
- **bae64d** — runs on every device; joins the tailnet via tsnet, reports presence, executes built-in capabilities, hosts the local IPC for apps, ships outbox events upward.
- **bae64** — user-facing CLI: `bae64 chat`, `bae64 devices`, `bae64 capabilities`.
- **bae64-app-shell** — proof-of-life third-party app; registers `shell.run` (whitelisted commands).

See `bae64-mvp.md` for the design and `plans/` for milestone plans.

## Built-in capabilities (M2)

- `bae64.open_url(url)` — open in default browser
- `bae64.notify(title, body)` — system notification
- `bae64.clipboard_set(text)` / `bae64.clipboard_get()`
- `bae64.reveal_file(path)` — show in file manager
- `bae64.capture_screenshot(display?)` — returns base64 PNG (download-kind in M3)

## M1 quickstart

Prereqs:
- Go 1.26.1 (managed by `mise`; see `mise.toml`).
- A Tailscale tailnet you control.
- macOS: notifications work out of the box.
- Linux: install `libnotify-bin` (for `notify-send`) and `xclip` or `xsel` (for clipboard). Presence detection is X11-only; Wayland sessions report `active=true, idle=0`.
- Windows: `Install-Module -Name BurntToast -Scope CurrentUser -Force`.

### 1. Build

```sh
mise install   # one-time, installs Go 1.26.1
go build ./cmd/bae64-server
go build ./cmd/bae64d
```

### 2. Configure server

Copy `examples/server.toml` to `server.toml` and edit `tailnet_name`.

### 3. Start server

```sh
./bae64-server --config server.toml
```

First run prints a `https://login.tailscale.com/a/...` URL — open it to authorize the tsnet node onto your tailnet. The server then comes up at `https://bae64-server.<tailnet>.ts.net/`.

### 4. Configure and start daemon (on a different machine, or same machine with a different `device_id`)

Copy `examples/daemon.toml`, edit `device_id`, `server_addr`, `tailnet_name`. Then:

```sh
./bae64d --config daemon.toml
```

First run: same tsnet auth flow, then automatic enrollment. Token cached under the daemon's `state_dir`.

### 5. Drive the fleet

```sh
# List devices
curl https://bae64-server.<tailnet>.ts.net/devices

# Open a URL on a specific device's default browser
curl -X POST https://bae64-server.<tailnet>.ts.net/dispatch \
  -H 'content-type: application/json' \
  -d '{"target_device":"desktop-1","capability":"bae64.open_url","args":{"url":"https://example.com"}}'

# Show a notification
curl -X POST https://bae64-server.<tailnet>.ts.net/dispatch \
  -H 'content-type: application/json' \
  -d '{"target_device":"desktop-1","capability":"bae64.notify","args":{"title":"hello","body":"from bae64"}}'
```

### M2 additions

```sh
# Watch the fleet as a stream of presence + offline events
curl -N https://bae64-server.<tailnet>.ts.net/subscribe

# Dispatch without target_device — server picks origin or most-recently-active
curl -X POST https://bae64-server.<tailnet>.ts.net/dispatch \
  -H 'content-type: application/json' \
  -d '{"origin_device":"laptop","capability":"bae64.notify","args":{"title":"hi","body":"there"}}'

# Set clipboard on a specific machine
curl -X POST https://bae64-server.<tailnet>.ts.net/dispatch \
  -H 'content-type: application/json' \
  -d '{"target_device":"desktop-1","capability":"bae64.clipboard_set","args":{"text":"hello"}}'
```

The daemon writes a `daemon_started` event to its own outbox on each launch; you'll see `events received` log lines on the server.

### M3: agent + apps + chat

Set `ANTHROPIC_API_KEY` in the bae64-server environment to enable `/chat`. Then:

```sh
# Build everything
go build ./cmd/bae64-server ./cmd/bae64d ./cmd/bae64 ./cmd/bae64-app-shell

# On a device with bae64d running, start the demo app
./bae64-app-shell

# From any device on the tailnet
export BAE64_SERVER=bae64-server.<tailnet>.ts.net
export BAE64_TAILNET=<tailnet>.ts.net
./bae64 capabilities                           # see fleet, including shell.run
./bae64 chat "open https://example.com"        # streams agent response
./bae64 chat "run 'ls -la' on desktop-1"       # tools + tool_use traces on stderr
```

The agent picks `<device>--<capability>` tools, dispatches via the same `/dispatch` path the operator uses, and feeds tool results back. Defaults to the device the user typed from unless they say otherwise.

## Notes

- Tokens have a 24h TTL in M1; if the daemon's token expires, delete `<state_dir>/token` and restart to re-enroll.
- The server's biscuit keypair lives at `<server-state-dir>/server-private.key`. **Losing this file invalidates all tokens** — every daemon must re-enroll.
- M1 doesn't gate `/dispatch` or `/devices` with biscuit; tailnet ACLs are the only access control. Don't expose bae64-server outside your tailnet.
