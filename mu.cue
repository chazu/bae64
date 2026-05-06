package mu

plugins: [{
	name: "go"
	command: ["bb", "/Users/chazu/.mu/plugins/go/bundle-ea33df5f454a/plugin.bb"]
}, {
	name: "remote-file"
	command: ["bb", "/Users/chazu/.mu/plugins/remote-file/bundle-a1ca5af35867/plugin.bb"]
}, {
	name: "remote-exec"
	command: ["bb", "/Users/chazu/.mu/plugins/remote-exec/bundle-7ffd90b02b6b/plugin.bb"]
}, {
	name: "pass"
	command: ["bb", "/Users/chazu/.mu/plugins/pass/bundle-d9395f480dab/plugin.bb"]
}]

_bins: ["bae64", "bae64d", "bae64-server", "bae64-app-shell"]

_platforms: [
	{name: "darwin-arm64", goos:  "darwin", goarch: "arm64", ext: ""},
	{name: "linux-arm64", goos:   "linux", goarch:  "arm64", ext: ""},
	{name: "windows-amd64", goos: "windows", goarch: "amd64", ext: ".exe"},
]

_renge: {
	host:    "192.168.1.104"
	user:    "chazu"
	port:    22
	sshPass: "pass:Servers/home/chazu@renge"
}

targets: [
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

	// ─── deploy/renge ────────────────────────────────────────────────────
	{
		target:    "//deploy/renge/user"
		toolchain: "remote-exec"
		sources: []
		config: {
			host: _renge.host
			user: _renge.user
			port: _renge.port
			command: ["bash", "-c", """
				set -euo pipefail
				getent group bae64 >/dev/null || groupadd --system bae64
				id -u bae64 >/dev/null 2>&1 || useradd --system --gid bae64 --home-dir /var/lib/bae64-server --shell /usr/sbin/nologin bae64
				install -d -m 0755 -o root -g root /etc/bae64-server
				install -d -m 0700 -o bae64 -g bae64 /var/lib/bae64-server
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		target:    "//deploy/renge/binary"
		toolchain: "remote-file"
		sources: ["dist/bae64-server-linux-arm64"]
		deps: ["//cmd/bae64-server/linux-arm64", "//deploy/renge/user"]
		config: {
			host:  _renge.host
			user:  _renge.user
			port:  _renge.port
			path:  "/usr/local/bin/bae64-server"
			mode:  "0755"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		target:    "//deploy/renge/config"
		toolchain: "remote-file"
		sources: ["deploy/server.toml"]
		deps: ["//deploy/renge/user"]
		config: {
			host:  _renge.host
			user:  _renge.user
			port:  _renge.port
			path:  "/etc/bae64-server/server.toml"
			mode:  "0644"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		target:    "//deploy/renge/env"
		toolchain: "remote-exec"
		sources: []
		deps: ["//deploy/renge/user"]
		config: {
			host: _renge.host
			user: _renge.user
			port: _renge.port
			command: ["bash", "-c", """
				set -euo pipefail
				umask 077
				tmp=$(mktemp)
				printf 'TS_AUTHKEY=%s\\n' "$TS_AUTHKEY" > "$tmp"
				install -m 0600 -o bae64 -g bae64 "$tmp" /etc/bae64-server/env
				rm -f "$tmp"
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: {
			SSH_PASS:    _renge.sshPass
			TS_AUTHKEY:  "pass:bae64/renge/ts-authkey"
		}
	},
	{
		target:    "//deploy/renge/unit"
		toolchain: "remote-file"
		sources: ["deploy/bae64-server.service"]
		deps: ["//deploy/renge/user"]
		config: {
			host:  _renge.host
			user:  _renge.user
			port:  _renge.port
			path:  "/etc/systemd/system/bae64-server.service"
			mode:  "0644"
			owner: "root"
			group: "root"
			sudo:  true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		target:    "//deploy/renge/enable"
		toolchain: "remote-exec"
		sources: []
		deps: [
			"//deploy/renge/binary",
			"//deploy/renge/config",
			"//deploy/renge/env",
			"//deploy/renge/unit",
		]
		config: {
			host: _renge.host
			user: _renge.user
			port: _renge.port
			// Idempotent: enable is no-op if already enabled. Restart
			// always cycles the unit so config/binary changes take effect.
			// Healthcheck: wait 8s for stability window, then require
			// the unit to be active AND have <3 recent restarts (catch
			// crash loops where it briefly flips to active between
			// systemd-driven restarts).
			command: ["bash", "-c", """
				set -euo pipefail
				systemctl daemon-reload
				systemctl enable bae64-server >/dev/null
				systemctl restart bae64-server
				sleep 8
				if ! systemctl is-active --quiet bae64-server; then
				  echo "bae64-server not active after restart" >&2
				  systemctl status bae64-server --no-pager -l | tail -30 >&2
				  exit 1
				fi
				restarts=$(systemctl show -p NRestarts --value bae64-server)
				if [ "${restarts:-0}" -gt 2 ]; then
				  echo "bae64-server crash-looping (NRestarts=$restarts)" >&2
				  journalctl -u bae64-server -n 40 --no-pager >&2
				  exit 1
				fi
				echo "bae64-server active, NRestarts=$restarts"
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		// Manual escape hatch. Use when authkey rotated, tsnet state
		// corrupted, or first-boot auth got stuck in NoState.
		// Not depended on by //deploy/renge — run explicitly:
		//   mu build //deploy/renge/reset-state && mu build //deploy/renge
		target:    "//deploy/renge/reset-state"
		toolchain: "remote-exec"
		sources: []
		config: {
			host: _renge.host
			user: _renge.user
			port: _renge.port
			command: ["bash", "-c", """
				set -euo pipefail
				systemctl stop bae64-server || true
				rm -rf /var/lib/bae64-server/tsnet-bae64-renge
				echo "tsnet state wiped; next start will consume TS_AUTHKEY"
				"""]
			sudo:   true
			impure: true
		}
		sealed_inputs: SSH_PASS: _renge.sshPass
	},
	{
		target:    "//deploy/renge"
		toolchain: "shell"
		kind:      "kit"
		sources: []
		deps: ["//deploy/renge/enable"]
		config: {
			command: ["true"]
			impure:  false
		}
	},
]
