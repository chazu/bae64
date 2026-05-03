// bae64d is the per-device gateway daemon. It joins the tailnet, enrolls
// with bae64-server on first run, sends heartbeats, and serves /cmd for
// inbound capability dispatches.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"encoding/json"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/builtin/clipboard"
	"github.com/chazu/bae64/internal/builtin/notify"
	"github.com/chazu/bae64/internal/builtin/openurl"
	"github.com/chazu/bae64/internal/builtin/revealfile"
	"github.com/chazu/bae64/internal/builtin/screenshot"
	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/internal/config"
	"github.com/chazu/bae64/internal/daemon"
	"github.com/chazu/bae64/internal/ipc"
	"github.com/chazu/bae64/internal/presence"
	"github.com/chazu/bae64/internal/store"
	"github.com/chazu/bae64/internal/transport"
)

const Version = "0.1.0-m1"

func main() {
	cfgPath := flag.String("config", "daemon.toml", "path to daemon.toml")
	flag.Parse()

	cfg, err := config.LoadDaemon(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}

	logger := makeLogger(cfg.LogLevel)
	logger = logger.With("device_id", cfg.DeviceID)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	node, err := transport.Bringup(ctx, transport.BringupOptions{
		Hostname: cfg.DeviceID,
		StateDir: cfg.StateDir,
		Logger:   logger,
	})
	if err != nil {
		logger.Error("tsnet bringup", "err", err)
		os.Exit(1)
	}
	defer node.Close()
	logger.Info("tsnet ready", "hostname", cfg.DeviceID)

	serverBase := fmt.Sprintf("https://%s", cfg.ServerAddr)

	pubKeyPath := filepath.Join(cfg.StateDir, "server-public.key")

	tok, err := daemon.LoadToken(cfg.StateDir)
	if err != nil {
		logger.Error("load token", "err", err)
		os.Exit(1)
	}
	if tok == nil {
		logger.Info("no token, enrolling")
		tok, err = enroll(ctx, node.HTTPClient(), serverBase, cfg, pubKeyPath, logger)
		if err != nil {
			logger.Error("enroll", "err", err)
			os.Exit(1)
		}
	}

	pub, err := auth.LoadPublicKey(pubKeyPath)
	if err != nil {
		// First run after enroll, or stale state — fetch from server.
		logger.Warn("public key missing, fetching from server", "err", err)
		if err := fetchPublicKey(ctx, node.HTTPClient(), serverBase, pubKeyPath); err != nil {
			logger.Error("fetch public key", "err", err)
			os.Exit(1)
		}
		pub, err = auth.LoadPublicKey(pubKeyPath)
		if err != nil {
			logger.Error("reload public key", "err", err)
			os.Exit(1)
		}
	}
	verifier := auth.NewVerifier(pub)

	caps := capability.NewRegistry()
	for _, fn := range []func(*capability.Registry) error{
		openurl.Register,
		notify.Register,
		clipboard.Register,
		revealfile.Register,
		screenshot.Register,
	} {
		if err := fn(caps); err != nil {
			logger.Error("register builtin", "err", err)
			os.Exit(1)
		}
	}
	names := make([]string, 0)
	for _, m := range caps.Manifests() {
		names = append(names, m.Name)
	}
	logger.Info("builtins registered", "capabilities", names)

	cmd := &daemon.CmdHandler{
		DeviceID:     cfg.DeviceID,
		Verifier:     verifier,
		Capabilities: caps,
	}
	mw := transport.Middleware(logger, node.LC)
	httpSrv := &http.Server{Handler: mw(cmd.Routes(verifier))}

	hb := &daemon.Heartbeater{
		Client:     node.HTTPClient(),
		ServerBase: serverBase,
		DeviceID:   cfg.DeviceID,
		Version:    Version,
		Token:      tok,
		Logger:     logger,
	}
	go func() {
		err := hb.Run(ctx)
		if daemon.IsReenrollError(err) {
			logger.Warn("server requires re-enroll; restart bae64d after deleting token")
			cancel()
		}
	}()

	pr := &daemon.PresenceReporter{
		Source:     presence.New(),
		Client:     node.HTTPClient(),
		ServerBase: serverBase,
		DeviceID:   cfg.DeviceID,
		Token:      tok,
		Logger:     logger,
	}
	go func() {
		if err := pr.Run(ctx); err != nil && err != context.Canceled {
			logger.Warn("presence reporter exited", "err", err)
		}
	}()

	stores := daemon.NewStoreSet(cfg.StateDir)
	defer stores.CloseAll()

	shipper := &daemon.Shipper{
		Client:     node.HTTPClient(),
		ServerBase: serverBase,
		Token:      tok,
		Logger:     logger,
	}
	stores.OnNew = func(st *store.Store) {
		shipper.AddStore(st)
	}

	selfStore, err := stores.GetOrOpen("bae64d")
	if err != nil {
		logger.Error("open self store", "err", err)
		os.Exit(1)
	}
	startEv, _ := json.Marshal(map[string]any{
		"event":     "daemon_started",
		"device_id": cfg.DeviceID,
		"version":   Version,
		"ts":        time.Now().UTC(),
	})
	if _, err := selfStore.EnqueueDirect(ctx, "lifecycle", startEv); err != nil {
		logger.Warn("enqueue startup event", "err", err)
	}

	go func() {
		if err := shipper.Run(ctx); err != nil && err != context.Canceled {
			logger.Warn("shipper exited", "err", err)
		}
	}()

	publisher := &daemon.CapabilityPublisher{
		Client:     node.HTTPClient(),
		ServerBase: serverBase,
		DeviceID:   cfg.DeviceID,
		Token:      tok,
		Caps:       caps,
	}
	if err := publisher.PublishOnce(ctx); err != nil {
		logger.Warn("initial publish capabilities", "err", err)
	}

	secret, err := ipc.GenerateAndPersistSecret(cfg.StateDir)
	if err != nil {
		logger.Error("ipc secret", "err", err)
		os.Exit(1)
	}
	ipcListener := &ipc.Listener{
		Secret:       secret,
		Capabilities: caps,
		Stores:       stores,
		Logger:       logger,
		HTTPClient:   &http.Client{Timeout: 30 * time.Second},
		OnRegistry: func() {
			publisher.Trigger(ctx)
		},
	}
	port, err := ipcListener.Start(ctx)
	if err != nil {
		logger.Error("ipc start", "err", err)
		os.Exit(1)
	}
	if err := ipc.WritePortFile(cfg.StateDir, port); err != nil {
		logger.Warn("write port file", "err", err)
	}
	logger.Info("local ipc listening", "port", port)

	go func() {
		logger.Info("listening on tailnet :443")
		if err := httpSrv.Serve(node.Listener); err != nil && err != http.ErrServerClosed {
			logger.Error("http serve", "err", err)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	_ = httpSrv.Shutdown(shutCtx)
}

func enroll(ctx context.Context, hc *http.Client, serverBase string, cfg *config.Daemon, pubKeyPath string, logger *slog.Logger) ([]byte, error) {
	resp, err := daemon.Enroll(ctx, hc, serverBase, cfg.DeviceID, Version)
	if err != nil {
		return nil, err
	}
	if err := daemon.SaveToken(cfg.StateDir, resp.Token); err != nil {
		return nil, fmt.Errorf("save token: %w", err)
	}
	if err := fetchPublicKey(ctx, hc, serverBase, pubKeyPath); err != nil {
		return nil, fmt.Errorf("fetch public key: %w", err)
	}
	logger.Info("enrolled", "expires_at", resp.ExpiresAt)
	return resp.Token, nil
}

// fetchPublicKey grabs the server's biscuit public key over the tailnet.
// In M1 this is exposed as a static file via /server-public.key — we'll
// add a proper endpoint when there's a reason to (e.g., key rotation).
func fetchPublicKey(ctx context.Context, hc *http.Client, serverBase, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serverBase+"/server-public.key", nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("public key fetch: status %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return err
	}
	return nil
}

func makeLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lv}
	var h slog.Handler
	if isTTY(os.Stderr) {
		h = slog.NewTextHandler(os.Stderr, opts)
	} else {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(h)
}

func isTTY(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}
