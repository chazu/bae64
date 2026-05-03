// Package transport wraps tsnet bringup and provides shared HTTP middleware
// for both bae64d and bae64-server. Every HTTP listener in the system goes
// through Bringup so the WhoIs hook is uniformly available.
package transport

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tsnet"
)

type Node struct {
	Server   *tsnet.Server
	Listener net.Listener
	LC       *tailscaleLocalClient
}

type tailscaleLocalClient struct {
	srv *tsnet.Server
}

func (c *tailscaleLocalClient) WhoIs(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error) {
	lc, err := c.srv.LocalClient()
	if err != nil {
		return nil, err
	}
	return lc.WhoIs(ctx, remoteAddr)
}

type BringupOptions struct {
	Hostname string
	StateDir string
	Logger   *slog.Logger
}

// Bringup starts a tsnet server, joins the tailnet using state under
// <StateDir>/tsnet-<Hostname>, and returns a TLS listener on :443 plus a
// helper for WhoIs lookups. First-run requires the user to follow the
// auth URL printed to stderr by tsnet.
func Bringup(ctx context.Context, opts BringupOptions) (*Node, error) {
	if opts.Hostname == "" {
		return nil, fmt.Errorf("transport: hostname required")
	}
	if opts.StateDir == "" {
		return nil, fmt.Errorf("transport: state_dir required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}

	srv := &tsnet.Server{
		Hostname: opts.Hostname,
		Dir:      filepath.Join(opts.StateDir, "tsnet-"+opts.Hostname),
		Logf:     func(format string, args ...any) { opts.Logger.Debug(fmt.Sprintf(format, args...)) },
	}

	if _, err := srv.Up(ctx); err != nil {
		return nil, fmt.Errorf("tsnet up: %w", err)
	}

	ln, err := srv.ListenTLS("tcp", ":443")
	if err != nil {
		_ = srv.Close()
		return nil, fmt.Errorf("tsnet listen :443: %w", err)
	}

	return &Node{
		Server:   srv,
		Listener: ln,
		LC:       &tailscaleLocalClient{srv: srv},
	}, nil
}

func (n *Node) Close() error {
	if err := n.Listener.Close(); err != nil {
		return err
	}
	return n.Server.Close()
}

// HTTPClient returns an http.Client whose transport routes connections
// through this tsnet node, so outbound requests appear on the tailnet
// with the node's identity.
func (n *Node) HTTPClient() *http.Client {
	return n.Server.HTTPClient()
}
