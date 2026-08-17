package mu

import "strings"

plugins: [
	{name: "go", command:          ["bb", "/Users/chazu/.mu/plugins/go/bundle-ea33df5f454a/plugin.bb"]},
	{name: "remote-file", command: ["bb", "/Users/chazu/.mu/plugins/remote-file/bundle-a1ca5af35867/plugin.bb"]},
	{name: "remote-exec", command: ["bb", "/Users/chazu/.mu/plugins/remote-exec/bundle-7ffd90b02b6b/plugin.bb"]},
	{name: "pass", command:        ["bb", "/Users/chazu/.mu/plugins/pass/bundle-d9395f480dab/plugin.bb"]},
]

// ─── build matrix ────────────────────────────────────────────────────────
_bins: ["bae64", "bae64d", "bae64-server", "bae64-app-shell"]

_platforms: [
	{name: "darwin-arm64", goos:  "darwin", goarch:  "arm64", ext: ""},
	{name: "linux-arm64", goos:   "linux", goarch:   "arm64", ext: ""},
	{name: "windows-amd64", goos: "windows", goarch: "amd64", ext: ".exe"},
]

// ─── host: linux/systemd remote (deploys bae64-server) ───────────────────
// Add another box by appending to _linuxServerHosts. Per-host fields cover
// SSH access, the binary to ship, and the env-file contents (split into
// `sealedEnv` for secrets that travel via sealed_inputs and `plainEnv` for
// non-secret literals embedded in the deploy script).

#LinuxServerHost: {
	name:    string
	address: string
	sshUser: string
	sshPort: int | *22
	sshPass: string

	serviceName: string | *"bae64-server"
	serviceUser: string | *"bae64"
	stateDir:    string | *"/var/lib/bae64-server"
	binaryDst:   string | *"/usr/local/bin/\(serviceName)"
	configDst:   string | *"/etc/\(serviceName)/server.toml"
	unitDst:     string | *"/etc/systemd/system/\(serviceName).service"
	envDst:      string | *"/etc/\(serviceName)/env"

	// Build artifacts to ship.
	binaryTarget: string | *"//cmd/bae64-server/linux-arm64"
	binarySrc:    string | *"dist/bae64-server-linux-arm64"
	configSrc:    string | *"deploy/server.toml"
	unitSrc:      string | *"deploy/bae64-server.service"

	sealedEnv: [string]: string
	plainEnv: [string]:  string
}

_renge: #LinuxServerHost & {
	name:    "renge"
	address: "192.168.1.104"
	sshUser: "chazu"
	sshPass: "pass:Servers/home/chazu@renge"
	sealedEnv: {
		TS_AUTHKEY:          "pass:bae64/renge/ts-authkey"
		BAE64_AGENT_API_KEY: "pass:bae64/openrouter/api-key"
	}
	plainEnv: {
		BAE64_AGENT_BASE_URL: "https://openrouter.ai/api/v1"
		BAE64_AGENT_MODEL:    "moonshotai/kimi-k2.6"
	}
}

_linuxServerHosts: [_renge]

// ─── host: macOS/launchd local (installs bae64d) ─────────────────────────

#MacDaemonHost: {
	name:        string
	deviceID:    string
	authKeyRef:  string // pass path
	configSrc:   string | *"deploy/\(name)/daemon.toml"
	binaryTarget: string | *"//cmd/bae64d/darwin-arm64"
	binarySrc:    string | *"dist/bae64d-darwin-arm64"
	stateDirEnv:  string | *"$HOME/Library/Application Support/bae64"
	plistLabel:   string | *"cloud.bae64.daemon"
}

_nikaido: #MacDaemonHost & {
	name:       "nikaido"
	deviceID:   "bae64-nikaido"
	authKeyRef: "bae64/nikaido/ts-authkey"
}

_macHosts: [_nikaido]

// ─── targets ─────────────────────────────────────────────────────────────

targets: [
	// build matrix
	for bin in _bins for p in _platforms {
		target:    "//cmd/\(bin)/\(p.name)"
		toolchain: "go"
		sources: ["go.mod", "go.sum", "cmd/\(bin)/*.go", "internal/**/*.go"]
		config: {
			output:   "dist/\(bin)-\(p.name)\(p.ext)"
			pkg:      "./cmd/\(bin)"
			goos:     p.goos
			goarch:   p.goarch
			trimpath: true
		}
	},
	{
		target:    "//build/all"
		toolchain: "shell"
		kind:      "kit"
		sources: []
		deps: [for bin in _bins for p in _platforms {"//cmd/\(bin)/\(p.name)"}]
		config: {
			command: ["true"]
			impure:  false
		}
	},

	// ─── install CLI locally (macOS, codesigned) ────────────────────────
	{
		target:    "//install/cli"
		toolchain: "shell"
		sources: []
		deps: ["//cmd/bae64/darwin-arm64"]
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				bin="dist/bae64-darwin-arm64"
				dst="$(go env GOPATH)/bin/bae64"
				ent=$(mktemp /tmp/bae64-ent.XXXXXX.plist)
				trap 'rm -f "$ent"' EXIT
				cat > "$ent" <<'PLIST'
				<?xml version="1.0" encoding="UTF-8"?>
				<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
				<plist version="1.0">
				<dict>
				    <key>com.apple.security.network.client</key><true/>
				    <key>com.apple.security.network.server</key><true/>
				</dict>
				</plist>
				PLIST
				codesign --force --sign - --entitlements "$ent" "$bin"
				install -m 0755 "$bin" "$dst"
				echo "installed $dst (ad-hoc signed)"
				"""]
			impure: true
		}
	},

	// ─── per linux server host ───────────────────────────────────────────
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)/user"
		toolchain: "remote-exec"
		sources: []
		config: {
			host: h.address
			user: h.sshUser
			port: h.sshPort
			command: ["bash", "-c", """
				set -euo pipefail
				getent group \(h.serviceUser) >/dev/null || groupadd --system \(h.serviceUser)
				id -u \(h.serviceUser) >/dev/null 2>&1 || useradd --system --gid \(h.serviceUser) --home-dir \(h.stateDir) --shell /usr/sbin/nologin \(h.serviceUser)
				install -d -m 0755 -o root -g root /etc/\(h.serviceName)
				install -d -m 0700 -o \(h.serviceUser) -g \(h.serviceUser) \(h.stateDir)
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)/binary"
		toolchain: "remote-file"
		sources: [h.binarySrc]
		deps: [h.binaryTarget, "//deploy/\(h.name)/user"]
		config: {
			host:  h.address
			user:  h.sshUser
			port:  h.sshPort
			path:  h.binaryDst
			mode:  "0755"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)/config"
		toolchain: "remote-file"
		sources: [h.configSrc]
		deps: ["//deploy/\(h.name)/user"]
		config: {
			host:  h.address
			user:  h.sshUser
			port:  h.sshPort
			path:  h.configDst
			mode:  "0644"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		// Env file: writes both sealed (env-injected) and plain (literal)
		// keys via printf into a temp file, then atomically installs.
		let envBody = strings.Join([
			for k, _ in h.sealedEnv {"  printf '\(k)=%s\\n' \"$\(k)\""},
			for k, v in h.plainEnv {"  printf '\(k)=%s\\n' '\(v)'"},
		], "\n")
		let envScript = """
			set -euo pipefail
			umask 077
			tmp=$(mktemp)
			{
			\(envBody)
			} > "$tmp"
			install -m 0600 -o \(h.serviceUser) -g \(h.serviceUser) "$tmp" \(h.envDst)
			rm -f "$tmp"
			"""
		target:    "//deploy/\(h.name)/env"
		toolchain: "remote-exec"
		sources: []
		deps: ["//deploy/\(h.name)/user"]
		config: {
			host: h.address
			user: h.sshUser
			port: h.sshPort
			command: ["bash", "-c", envScript]
			sudo:   true
			impure: true
		}
		sealed_inputs: {SSH_PASS: h.sshPass} & h.sealedEnv
	},
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)/unit"
		toolchain: "remote-file"
		sources: [h.unitSrc]
		deps: ["//deploy/\(h.name)/user"]
		config: {
			host:  h.address
			user:  h.sshUser
			port:  h.sshPort
			path:  h.unitDst
			mode:  "0644"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)/enable"
		toolchain: "remote-exec"
		sources: []
		deps: [
			"//deploy/\(h.name)/binary",
			"//deploy/\(h.name)/config",
			"//deploy/\(h.name)/env",
			"//deploy/\(h.name)/unit",
		]
		config: {
			host: h.address
			user: h.sshUser
			port: h.sshPort
			command: ["bash", "-c", """
				set -euo pipefail
				systemctl daemon-reload
				systemctl enable \(h.serviceName) >/dev/null
				systemctl restart \(h.serviceName)
				sleep 8
				if ! systemctl is-active --quiet \(h.serviceName); then
				  echo "\(h.serviceName) not active after restart" >&2
				  systemctl status \(h.serviceName) --no-pager -l | tail -30 >&2
				  exit 1
				fi
				restarts=$(systemctl show -p NRestarts --value \(h.serviceName))
				if [ "${restarts:-0}" -gt 2 ]; then
				  echo "\(h.serviceName) crash-looping (NRestarts=$restarts)" >&2
				  journalctl -u \(h.serviceName) -n 40 --no-pager >&2
				  exit 1
				fi
				echo "\(h.serviceName) active, NRestarts=$restarts"
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		// Manual escape hatch. Run when authkey rotates, tsnet state
		// corrupts, or first-boot auth gets stuck in NoState.
		target:    "//deploy/\(h.name)/reset-state"
		toolchain: "remote-exec"
		sources: []
		config: {
			host: h.address
			user: h.sshUser
			port: h.sshPort
			command: ["bash", "-c", """
				set -euo pipefail
				systemctl stop \(h.serviceName) || true
				rm -rf \(h.stateDir)/tsnet-\(h.name)
				echo "tsnet state wiped; next start will consume TS_AUTHKEY"
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: h.sshPass
	},
	for h in _linuxServerHosts {
		target:    "//deploy/\(h.name)"
		toolchain: "shell"
		kind:      "kit"
		sources: []
		deps: ["//deploy/\(h.name)/enable"]
		config: {
			command: ["true"]
			impure:  false
		}
	},

	// ─── per mac daemon host ─────────────────────────────────────────────
	for h in _macHosts {
		target:    "//install/\(h.name)/dirs"
		toolchain: "shell"
		sources: []
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				mkdir -p "\(h.stateDirEnv)/bin"
				mkdir -p "$HOME/Library/LaunchAgents"
				mkdir -p "$HOME/Library/Logs"
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		target:    "//install/\(h.name)/binary"
		toolchain: "shell"
		sources: [h.binarySrc]
		deps: [h.binaryTarget, "//install/\(h.name)/dirs"]
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				install -m 0755 \(h.binarySrc) "\(h.stateDirEnv)/bin/bae64d"
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		target:    "//install/\(h.name)/config"
		toolchain: "shell"
		sources: [h.configSrc]
		deps: ["//install/\(h.name)/dirs"]
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				install -m 0644 \(h.configSrc) "\(h.stateDirEnv)/daemon.toml"
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		// Built-in shell toolchain doesn't propagate sealed_inputs, so we
		// pull TS_AUTHKEY from pass directly. Plist is mode 0600.
		target:    "//install/\(h.name)/plist"
		toolchain: "shell"
		sources: []
		deps: ["//install/\(h.name)/dirs"]
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				TS_AUTHKEY=$(pass show \(h.authKeyRef) | head -1)
				if [ -z "$TS_AUTHKEY" ]; then
				  echo "empty TS_AUTHKEY from pass" >&2
				  exit 1
				fi
				plist="$HOME/Library/LaunchAgents/\(h.plistLabel).plist"
				bin="\(h.stateDirEnv)/bin/bae64d"
				cfg="\(h.stateDirEnv)/daemon.toml"
				logs_out="$HOME/Library/Logs/bae64-daemon.log"
				logs_err="$HOME/Library/Logs/bae64-daemon.err.log"
				umask 077
				cat > "$plist".tmp <<PLIST
				<?xml version="1.0" encoding="UTF-8"?>
				<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
				<plist version="1.0">
				<dict>
				    <key>Label</key><string>\(h.plistLabel)</string>
				    <key>ProgramArguments</key>
				    <array>
				        <string>$bin</string>
				        <string>--config</string>
				        <string>$cfg</string>
				    </array>
				    <key>EnvironmentVariables</key>
				    <dict>
				        <key>TS_AUTHKEY</key><string>$TS_AUTHKEY</string>
				    </dict>
				    <key>RunAtLoad</key><true/>
				    <key>KeepAlive</key><true/>
				    <key>StandardOutPath</key><string>$logs_out</string>
				    <key>StandardErrorPath</key><string>$logs_err</string>
				    <key>ProcessType</key><string>Background</string>
				</dict>
				</plist>
				PLIST
				chmod 0600 "$plist".tmp
				mv "$plist".tmp "$plist"
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		target:    "//install/\(h.name)/load"
		toolchain: "shell"
		sources: []
		deps: [
			"//install/\(h.name)/binary",
			"//install/\(h.name)/config",
			"//install/\(h.name)/plist",
		]
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				plist="$HOME/Library/LaunchAgents/\(h.plistLabel).plist"
				domain="gui/$(id -u)"
				label="\(h.plistLabel)"
				if launchctl print "$domain/$label" >/dev/null 2>&1; then
				  launchctl bootout "$domain/$label" 2>/dev/null || true
				  # bootout returns before launchd releases the slot; wait
				  # until print fails or 5s elapse.
				  for i in 1 2 3 4 5; do
				    launchctl print "$domain/$label" >/dev/null 2>&1 || break
				    sleep 1
				  done
				fi
				launchctl bootstrap "$domain" "$plist"
				launchctl kickstart -k "$domain/$label"
				sleep 3
				if ! launchctl print "$domain/$label" >/dev/null 2>&1; then
				  echo "$label not loaded" >&2
				  exit 1
				fi
				state=$(launchctl print "$domain/$label" | awk -F= '/state =/ {print $2; exit}' | tr -d ' ')
				echo "$label state=$state"
				if [ "$state" != "running" ] && [ "$state" != "spawn" ]; then
				  echo "unexpected state" >&2
				  tail -40 "$HOME/Library/Logs/bae64-daemon.err.log" 2>/dev/null >&2 || true
				  exit 1
				fi
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		target:    "//install/\(h.name)/reset-state"
		toolchain: "shell"
		sources: []
		config: {
			command: ["bash", "-c", """
				set -euo pipefail
				domain="gui/$(id -u)"
				label="\(h.plistLabel)"
				launchctl bootout "$domain/$label" 2>/dev/null || true
				rm -rf "\(h.stateDirEnv)/tsnet-\(h.deviceID)"
				rm -f  "\(h.stateDirEnv)/token"
				rm -f  "\(h.stateDirEnv)/server-public.key"
				echo "tsnet state, biscuit token, and server public key cleared"
				"""]
			impure: true
		}
	},
	for h in _macHosts {
		target:    "//install/\(h.name)"
		toolchain: "shell"
		kind:      "kit"
		sources: []
		deps: ["//install/\(h.name)/load"]
		config: {
			command: ["true"]
			impure:  false
		}
	},
]

