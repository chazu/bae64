# M4 — UI, TTS, and Tray Icon

## Architecture Constraint

bae64d stays **pure Go** (`CGO_ENABLED=0`). Anything needing CGo (3D rendering, tray icon) lives in a separate companion binary that talks to bae64d over existing local IPC.

## Component Split

```
bae64d (pure Go, headless daemon)
  ├── internal/tts/       — embedded TTS, pure Go
  └── local IPC (already exists)

bae64-companion (CGo allowed, separate binary)
  ├── tray icon (fyne.io/systray)
  ├── 3D mascot window (raylib-go)
  └── connects to bae64d via local IPC
```

---

## 1. TTS — Embedded, Pure Go

### Phase 1: SAM (ready today)

- Library: `vasilevp/sam` — pure Go port of Software Automatic Mouth
- Audio output: `ebitengine/oto` v3 — uses `ebitengine/purego`, no CGo
- Binary impact: ~39KB for TTS engine
- Voice quality: C64-era robot. Intelligible for short utterances.
- Pipeline: `sam.SayText("hello") → []byte PCM → oto.Player`

### Phase 2: Flite via WASM (upgrade path)

- Compile flite to wasm32-wasi (documented: jakubkonka.com/2019/04/20/wasi-flite.html)
- Embed .wasm blob via `//go:embed` (~5-15MB with voice data)
- Execute via `wazero` (zero-dependency pure-Go WASM runtime)
- Same oto v3 playback layer
- Better diphone voice quality, still `CGO_ENABLED=0`
- Build step: compile flite to WASI once, check in .wasm artifact

### Capability

Exposed as `bae64.tts_speak` capability (stream kind):
```json
{
  "name": "bae64.tts_speak",
  "kind": "call",
  "args_schema": { "text": "string", "rate": "number?" }
}
```

Lives in `internal/builtin/tts/` with the same registration pattern as other builtins.

---

## 2. System Tray — bae64-companion

### Library: `fyne.io/systray`

- Requires CGo (NSStatusItem on macOS, libappindicator on Linux, Shell_NotifyIcon on Windows)
- Owns main OS thread; spawns connection to bae64d in goroutine
- Icons: embedded PNG byte slices, 22x22 / 32x32

### Features

- Tooltip: "bae64d — connected (3 devices)" (dynamic via IPC queries)
- Menu items:
  - Status (device count, connection state)
  - Show/Hide Mascot (launches raylib window)
  - Open Web UI (future)
  - Quit
- Icon states: connected (green), disconnected (red), syncing (yellow)

### IPC Integration

bae64-companion is a regular IPC client — reads port file + secret from bae64d state dir, same as any app. Registers as `bae64.companion` with no capabilities (read-only consumer). Polls `/status` or subscribes to daemon events for live updates.

---

## 3. 3D Mascot — Raylib Window in bae64-companion

### Library: `gen2brain/raylib-go`

- CGo (links raylib C source into binary)
- Native glTF 2.0 loading + skeletal animation
- Transparent borderless always-on-top window
- Cross-platform OpenGL

### Scene Spec

- Window: ~200x300px, transparent background, always-on-top, borderless
- Model: one low-poly rigged character (~1-3k triangles), glTF/glb format
- Animations (baked in model): idle, talking, reaction/alert
- Lighting: single directional + ambient
- Camera: fixed orthographic or slight perspective

### Animation Triggers

bae64-companion listens on IPC for events:
- TTS speaking → play "talking" animation
- Notification received → play "reaction" animation
- Idle → loop "idle" animation

### Model Pipeline

Blender → export glTF 2.0 (.glb) → embed via `//go:embed` or load from data dir.

### Main Thread Conflict Resolution

Both systray and raylib want main OS thread. Solutions:
1. **Recommended**: systray on main thread, raylib in subprocess (spawn `bae64-mascot` as child process). Simple, crash-isolated.
2. Alternative: single binary with `runtime.LockOSThread()` and platform-specific tricks. Fragile.

If separate subprocess, bae64-companion spawns/manages the mascot process lifecycle. Communication via stdin/stdout JSON lines.

---

## 4. Binary Layout

```
cmd/
  bae64d/              # headless daemon (pure Go)
  bae64-companion/     # tray + mascot launcher (CGo)
  bae64-mascot/        # 3D window (CGo, optional separate process)
  bae64-server/        # central brain
  bae64/               # CLI
```

---

## 5. Build Considerations

| Binary | CGo | Cross-compile | Size |
|--------|-----|---------------|------|
| bae64d | No | Easy (GOOS/GOARCH) | ~15MB |
| bae64-companion | Yes | Needs platform toolchain | ~10MB |
| bae64-mascot | Yes | Needs platform toolchain + OpenGL | ~15MB |

Companion and mascot only need to build for platforms where desktop UI exists (not headless servers).

---

## 6. Milestones

### M4a — TTS in bae64d
- Add `internal/builtin/tts/` with SAM backend
- Add `ebitengine/oto` v3 for audio playback
- Register `bae64.tts_speak` capability
- Test: `curl POST /cmd` with tts_speak → hear audio

### M4b — Tray icon
- New `cmd/bae64-companion/` binary
- `fyne.io/systray` with basic menu
- Connect to bae64d IPC, show connection status
- Build for darwin-arm64, linux-arm64, windows-amd64

### M4c — 3D mascot
- New `cmd/bae64-mascot/` binary (or integrated in companion)
- Raylib-go transparent window with placeholder model
- JSON-lines protocol for animation triggers
- Companion spawns/manages mascot lifecycle

### M4d — Flite/WASM upgrade (optional)
- Build flite as wasm32-wasi
- Integrate via wazero in `internal/builtin/tts/`
- Swap SAM backend, keep same capability interface

---

## Consciously Deferred

- Neural TTS (Piper) — too large for embedded, consider as optional sidecar later
- Lip-sync from audio waveform — overkill for MVP
- Multiple voice selection
- Custom wake word / voice input
- macOS native SceneKit rendering
- Web-based mascot (Three.js in webview)
