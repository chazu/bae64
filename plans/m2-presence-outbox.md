# M2 — Presence + outbox + fuller built-in set

**Goal:** bae64-server has a live picture of which device the user is on, devices have durable local storage with an outbox shipping events upward, and the built-in capability set covers the day-to-day stuff (clipboard, file reveal, screenshot). Biscuit attenuation is exercised end-to-end.

**Definition of done:** A query like `which device am I active on?` is answerable from server state. An event written by a daemon survives a daemon restart and still ships to the server. Clipboard, reveal_file, and screenshot capabilities work on all three OSes.

---

## Pre-work decisions

- **SQLite driver:** `modernc.org/sqlite` (pure Go, no CGO). No extension support needed yet.
- **SSE library:** standard library `http.ResponseWriter` with `http.Flusher`. No third-party SSE dep.
- **Idle definition:** `active=true` if `idle_seconds < 120`. Tunable via daemon.toml later; constant for now.
- **Presence cadence:** push on state change OR every 30s heartbeat-style, whichever comes first. SSE keepalive comments every 15s.
- **Outbox shipping cadence:** drain every 5s when there's anything queued; back off to 30s when idle.

## New packages

```
internal/
  presence/         # platform-specific idle detection
    presence.go     # interface
    presence_darwin.go
    presence_linux.go    # X11 only — XScreenSaverQueryInfo
    presence_windows.go  # GetLastInputInfo
  store/
    schema.sql      # embedded via //go:embed
    store.go        # sqlite open, migrations
    outbox.go       # outbox table operations
  builtin/
    clipboard/      # _darwin _linux _windows
    revealfile/     # _darwin _linux _windows
    screenshot/     # _darwin _linux _windows
  router/
    router.go       # capability + presence + origin routing
    presence_view.go # server's read model of fleet presence
```

## Tasks

### T2.1 — presence interface and platform impls

`internal/presence/presence.go`:

```go
type Snapshot struct {
    DeviceID    string
    Active      bool
    IdleSeconds int
    Timestamp   time.Time
}

type Source interface {
    Snapshot() (Snapshot, error)
}
```

Per-OS impls:

- **Darwin:** `IOKit` via cgo OR shell out to `ioreg -c IOHIDSystem` and parse `HIDIdleTime`. Prefer the shell-out for M2 (no cgo); revisit if it's too slow. (It won't be — we sample at 5s.)
- **Linux (X11):** `XScreenSaverQueryInfo` via `golang.org/x/exp` or direct cgo to libXss. There's a pure-Go option — `github.com/jezek/xgb/xproto` + screensaver extension — prefer that.
- **Windows:** `GetLastInputInfo` via `golang.org/x/sys/windows`.

Wayland: not supported. If `WAYLAND_DISPLAY` is set and `DISPLAY` is not, log a warning and emit `active=true, idle_seconds=0` always. Don't pretend to detect.

### T2.2 — SSE telemetry stream

Daemon side: `internal/daemon/telemetry.go` opens a long-lived SSE connection to `https://<server>/telemetry` (POST with body containing the initial snapshot, then keep-alive). Reconnect with backoff on disconnect (1s, 2s, 4s, max 30s). On reconnect, immediately send current snapshot.

Server side: `POST /telemetry` accepts the connection, reads SSE events from the *body* (yes — body is a stream from the client). Actually simpler: device pushes via `POST /presence` with JSON body on every state change AND every 30s. Skip SSE for device→server direction. SSE belongs to server→subscribers.

**Decision: revise the doc.** Device→server is plain `POST /presence` on changes + heartbeat. SSE is server→agent/UI subscribers. This is simpler than bidirectional SSE and fits the actual traffic shape. Update `bae64-mvp.md` when this milestone starts.

### T2.3 — server presence aggregation

`internal/router/presence_view.go`: in-memory `map[deviceID]Snapshot` + RWMutex. Updated on `POST /presence`. Exposes:

- `Active() []string` — devices with `active=true`, sorted by most recent activity.
- `MostRecentlyActive() string` — single device pick for routing.
- `Subscribe() <-chan Event` — for SSE fanout to agent (M3) and dashboards.

Persisted alongside device registry on shutdown for warm restart.

### T2.4 — SQLite store + outbox

`internal/store/schema.sql`:

```sql
CREATE TABLE IF NOT EXISTS outbox (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  app_id      TEXT NOT NULL,
  kind        TEXT NOT NULL,            -- "event" | "blob_ref"
  payload     BLOB NOT NULL,             -- JSON
  created_at  INTEGER NOT NULL,
  shipped_at  INTEGER                    -- nullable; null = not yet shipped
);

CREATE INDEX IF NOT EXISTS outbox_unshipped ON outbox (id) WHERE shipped_at IS NULL;

-- per-app data tables created by apps via the daemon's /sql endpoint (M3)
```

`internal/store/store.go`: `Open(path string) (*Store, error)` runs migrations, returns handle. One DB per app at `<data-root>/apps/<app_id>.db`. Daemon owns connections.

`internal/store/outbox.go`:

- `Enqueue(tx *sql.Tx, appID, kind string, payload []byte) error` — caller passes a transaction so the app's data write and outbox enqueue are atomic.
- `NextBatch(limit int) ([]Row, error)` — returns up to N unshipped rows.
- `MarkShipped(ids []int64) error`.

### T2.5 — outbox shipper

`internal/daemon/shipper.go`: background goroutine in bae64d. Loops over all app DBs, drains outbox into batches, ships to `POST /events` on bae64-server with biscuit auth, marks shipped on success. On failure, exponential backoff. No retries-with-side-effects — outbox is the single source of truth for what's pending.

For M2, no real apps are writing to the outbox yet — exercise the path with a synthetic test event the daemon writes itself on startup.

### T2.6 — additional built-ins

All three follow the M1 capability template (`Args` struct, `Run`, per-OS files):

- **`bae64.clipboard_set(text)`** / **`bae64.clipboard_get()`** — `kind: call`. Use `golang.design/x/clipboard` (covers Darwin/Linux/Windows), or shell out (`pbcopy`/`xclip`/`clip.exe`) if the dep feels too heavy. Prefer the lib.
- **`bae64.reveal_file(path)`** — `kind: call`. Darwin: `open -R <path>`. Linux: `xdg-open <dir>` (no per-file selection, document the limitation). Windows: `explorer /select,<path>`.
- **`bae64.capture_screenshot()`** — `kind: download`. Returns PNG bytes. Use `github.com/kbinani/screenshot` (pure Go, all three OSes) and encode to PNG.

### T2.7 — biscuit attenuation

Until M2, server mints a single token with all caps. In M2:

- Server's `/dispatch` handler attenuates the daemon's token down to *just the requested capability* before forwarding. This exercises the attenuation path on every dispatch.
- Add tests that confirm: (a) attenuated token cannot widen, (b) attenuated token works for the allowed cap, (c) attenuated token rejected for any other cap.

`internal/auth/attenuate.go`: `func Attenuate(token []byte, restrict ...Restriction) ([]byte, error)`.

### T2.8 — routing logic

`internal/router/router.go`:

```go
func PickTarget(req Envelope, view *PresenceView, devices DeviceLookup) (deviceID string, err error) {
    if req.TargetDevice != "" {
        return req.TargetDevice, nil
    }
    if req.OriginDevice != "" {
        return req.OriginDevice, nil
    }
    return view.MostRecentlyActive(), nil
}
```

One function. It will grow; resist abstracting it now.

`/dispatch` handler: if `target_device` is empty, calls `PickTarget`, fills in the envelope, then forwards.

---

## Out of scope for M2

- App registration / local IPC (M3).
- JSON Schema validation (M3).
- Agent (M3).
- CLI (M3).
- Wayland presence.
- Outbox-driven materialized views on the server (deferred — server just receives events for now).
- Blob transfer (defer until an app actually needs it).

## Acceptance criteria

- [ ] Server's `/presence/active` endpoint returns the right device when the user moves between machines.
- [ ] Daemon restart does not lose unshipped outbox rows.
- [ ] Attenuated token works for its scoped capability and is rejected for others — covered by automated tests.
- [ ] All five built-ins (M1's two + M2's three) work on macOS, Linux X11, Windows.
- [ ] Server marks Wayland sessions as "presence unknown" rather than silently breaking.

## Risks / things to watch

- **Per-OS clipboard quirks.** Linux clipboard semantics (PRIMARY vs CLIPBOARD selections) are a known foot-gun. Document that we only target CLIPBOARD.
- **Screenshot on multi-monitor.** Default to primary display. Multi-monitor capture can be a flag later.
- **Outbox unbounded growth.** Add a `keep_shipped_for` config (default 7 days) and a periodic vacuum. Cheap to add now, painful later.
- **macOS notification permission.** Notifications via `osascript` may prompt the user the first time. Document. (BurntToast on Windows: same story.)
- **Presence sampling cost.** 5s polling is fine; if it ever shows up in profiles, switch to event-driven (mac IOKit notifications, X11 idle events) — but only if measured.
