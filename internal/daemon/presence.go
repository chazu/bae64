package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/presence"
	"github.com/chazu/bae64/proto"
)

const (
	// PresencePollInterval samples the local presence source.
	PresencePollInterval = 5 * time.Second
	// PresenceForceInterval pushes a snapshot even when nothing has changed,
	// so the server can distinguish "still active" from "stopped reporting."
	PresenceForceInterval = 30 * time.Second
)

type PresenceReporter struct {
	Source     presence.Source
	Client     *http.Client
	ServerBase string
	DeviceID   string
	Token      []byte
	Logger     *slog.Logger
}

// Run blocks until ctx is cancelled. Polls the local source every
// PresencePollInterval; pushes to the server on state change OR every
// PresenceForceInterval.
func (p *PresenceReporter) Run(ctx context.Context) error {
	t := time.NewTicker(PresencePollInterval)
	defer t.Stop()

	var (
		lastActive bool
		lastIdle   int
		lastPush   time.Time
		first      = true
	)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-t.C:
			snap, err := presence.SnapshotFrom(p.Source, p.DeviceID)
			if err != nil {
				p.Logger.Warn("presence sample", "err", err)
				continue
			}

			changed := first ||
				snap.Active != lastActive ||
				abs(snap.IdleSeconds-lastIdle) >= 30
			due := now.Sub(lastPush) >= PresenceForceInterval

			if !changed && !due {
				continue
			}

			if err := p.push(ctx, proto.PresenceUpdate(snap)); err != nil {
				p.Logger.Warn("presence push", "err", err)
				continue
			}
			lastActive = snap.Active
			lastIdle = snap.IdleSeconds
			lastPush = now
			first = false
		}
	}
}

func (p *PresenceReporter) push(ctx context.Context, u proto.PresenceUpdate) error {
	body, _ := json.Marshal(u)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.ServerBase+"/presence", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(p.Token))
	resp, err := p.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("presence status %d", resp.StatusCode)
	}
	return nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
