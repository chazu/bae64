// bae64-server is the central brain of a bae64 fleet. It runs on one
// machine, joins the tailnet via tsnet, mints biscuit tokens at enrollment,
// tracks devices and their heartbeats, and forwards operator-issued
// commands to the right daemon.
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chazu/bae64/internal/agent"
	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/config"
	"github.com/chazu/bae64/internal/server"
	"github.com/chazu/bae64/internal/transport"
)

func main() {
	cfgPath := flag.String("config", "server.toml", "path to server.toml")
	flag.Parse()

	cfg, err := config.LoadServer(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		os.Exit(1)
	}

	logger := makeLogger(cfg.LogLevel)

	pub, priv, err := auth.LoadOrCreateKeypair(cfg.StateDir)
	if err != nil {
		logger.Error("keypair", "err", err)
		os.Exit(1)
	}
	logger.Info("keypair ready", "state_dir", cfg.StateDir)

	reg, err := server.NewRegistry(cfg.StateDir)
	if err != nil {
		logger.Error("registry", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	node, err := transport.Bringup(ctx, transport.BringupOptions{
		Hostname: cfg.Hostname,
		StateDir: cfg.StateDir,
		Logger:   logger,
	})
	if err != nil {
		logger.Error("tsnet bringup", "err", err)
		os.Exit(1)
	}
	defer node.Close()
	logger.Info("tsnet ready", "hostname", cfg.Hostname)

	presence := server.NewPresenceView()
	caps := server.NewCapabilityMap()

	srv := &server.Server{
		Registry:     reg,
		Presence:     presence,
		Capabilities: caps,
		Issuer:       auth.NewIssuer(priv),
		Verifier:     auth.NewVerifier(pub),
		PublicKey:    []byte(hex.EncodeToString(pub)),
		HTTPClient:   node.HTTPClient(),
		CmdURLFor: func(deviceID string) string {
			return fmt.Sprintf("https://%s.%s/cmd", deviceID, cfg.TailnetName)
		},
	}
	if apiKey := os.Getenv("BAE64_AGENT_API_KEY"); apiKey != "" {
		baseURL := os.Getenv("BAE64_AGENT_BASE_URL")
		model := os.Getenv("BAE64_AGENT_MODEL")
		ag := agent.NewAgent(apiKey, baseURL, model, srv.Dispatcher(), srv.FleetView(), logger)
		srv.Chat = &server.ChatHandler{Agent: ag}
		logger.Info("agent enabled", "base_url", baseURL, "model", ag.Model)
	} else {
		logger.Warn("BAE64_AGENT_API_KEY not set; /chat disabled")
	}

	mw := transport.Middleware(logger, node.LC)
	httpSrv := &http.Server{Handler: mw(srv.Routes())}

	go runSweeper(ctx, reg, presence, caps, logger)
	go runSnapshotter(ctx, reg, logger)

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
	if err := reg.SaveSnapshot(); err != nil {
		logger.Warn("snapshot save", "err", err)
	}
}

func runSweeper(ctx context.Context, reg *server.Registry, presence *server.PresenceView, caps *server.CapabilityMap, logger *slog.Logger) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			flipped := reg.SweepOffline(now)
			for _, id := range flipped {
				logger.Info("device offline", "device_id", id)
				presence.EmitDeviceOffline(id)
				caps.Drop(id)
			}
		}
	}
}

func runSnapshotter(ctx context.Context, reg *server.Registry, logger *slog.Logger) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := reg.SaveSnapshot(); err != nil {
				logger.Warn("snapshot", "err", err)
			}
		}
	}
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
