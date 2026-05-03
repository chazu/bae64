// bae64-app-shell is a proof-of-life third-party app demonstrating the
// app↔daemon registration path. It exposes a single capability,
// `shell.run`, which executes a command from a small whitelist.
//
// The whitelist is hardcoded to keep this safe for demo purposes — pulling
// the choice of binary out of the user's request keeps the agent from
// accidentally turning this into RCE.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/chazu/bae64/internal/ipc"
	"github.com/chazu/bae64/proto"
)

const (
	AppID = "bae64.shell"
	Cap   = "shell.run"
)

// AllowedBinaries restricts which commands shell.run will execute.
var AllowedBinaries = map[string]bool{
	"git": true,
	"ls":  true,
	"cat": true,
}

type RunArgs struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

type RunResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func main() {
	stateDir := flag.String("state-dir", defaultDaemonStateDir(),
		"bae64d state dir (where local.port and local.secret live)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logger.Error("listen", "err", err)
		os.Exit(1)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	callback := fmt.Sprintf("http://127.0.0.1:%d", port)
	logger.Info("app listening", "callback", callback)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /cap/"+Cap, runHandler(logger))
	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logger.Error("serve", "err", err)
		}
	}()

	registerLoop(ctx, *stateDir, callback, logger)
}

func runHandler(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var args RunArgs
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			http.Error(w, "decode args: "+err.Error(), http.StatusBadRequest)
			return
		}
		if !AllowedBinaries[args.Command] {
			http.Error(w, "command not in allowlist: "+args.Command, http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, args.Command, args.Args...)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		exit := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		logger.Info("ran", "command", args.Command, "exit", exit)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(RunResult{
			ExitCode: exit,
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
		})
	}
}

// registerLoop registers with bae64d and re-registers on failure or
// daemon restart. Manifest registration is ephemeral — the daemon drops
// it on restart, so we keep a fast loop until the next register succeeds.
func registerLoop(ctx context.Context, stateDir, callback string, logger *slog.Logger) {
	manifest := proto.AppManifest{
		AppID: AppID,
		Capabilities: []proto.CapabilityManifest{
			{
				Name:        Cap,
				Description: "Run a whitelisted shell command (git, ls, cat) and return stdout/stderr.",
				Kind:        proto.KindCall,
				ArgsSchema: json.RawMessage(`{
					"$schema": "https://json-schema.org/draft/2020-12/schema",
					"type": "object",
					"properties": {
						"command": {"type": "string", "enum": ["git", "ls", "cat"]},
						"args": {"type": "array", "items": {"type": "string"}}
					},
					"required": ["command"],
					"additionalProperties": false
				}`),
			},
		},
	}

	hc := &http.Client{Timeout: 5 * time.Second}
	delay := 2 * time.Second
	var (
		mu       sync.Mutex
		lastPort int
	)
	for {
		if ctx.Err() != nil {
			return
		}
		port, secret, err := ipc.ReadPortAndSecret(stateDir)
		if err != nil {
			logger.Debug("daemon not ready", "err", err)
			sleep(ctx, delay)
			continue
		}
		mu.Lock()
		changed := port != lastPort
		lastPort = port
		mu.Unlock()

		if err := registerOnce(ctx, hc, port, secret, callback, manifest); err != nil {
			logger.Warn("register failed", "err", err)
			sleep(ctx, delay)
			continue
		}
		if changed {
			logger.Info("registered with daemon", "daemon_port", port)
		}
		// Re-register every 60s so a daemon restart picks us back up
		// within at most that window. Cheap; idempotent on the daemon.
		sleep(ctx, 60*time.Second)
	}
}

func registerOnce(ctx context.Context, hc *http.Client, port int, secret, callback string, m proto.AppManifest) error {
	body, _ := json.Marshal(ipc.AppRegistration{
		AppID:        m.AppID,
		CallbackURL:  callback,
		Capabilities: m.Capabilities,
	})
	url := fmt.Sprintf("http://127.0.0.1:%d/register", port)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(ipc.HeaderName, secret)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func defaultDaemonStateDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ".bae64"
	}
	return filepath.Join(base, "bae64")
}
