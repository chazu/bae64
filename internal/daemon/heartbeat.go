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
	"github.com/chazu/bae64/proto"
)

const HeartbeatInterval = 15 * time.Second

type Heartbeater struct {
	Client     *http.Client
	ServerBase string
	DeviceID   string
	Version    string
	Token      []byte
	Logger     *slog.Logger
}

// Run blocks until ctx is cancelled, sending heartbeats every
// HeartbeatInterval. On a 410 Gone the daemon should re-enroll; we surface
// that as an error so main can decide.
func (h *Heartbeater) Run(ctx context.Context) error {
	t := time.NewTicker(HeartbeatInterval)
	defer t.Stop()

	if err := h.tick(ctx); err != nil {
		h.Logger.Warn("first heartbeat", "err", err)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := h.tick(ctx); err != nil {
				if isReenroll(err) {
					return err
				}
				h.Logger.Warn("heartbeat", "err", err)
			}
		}
	}
}

type reenrollError struct{ inner error }

func (e *reenrollError) Error() string { return "re-enroll required: " + e.inner.Error() }

func isReenroll(err error) bool {
	_, ok := err.(*reenrollError)
	return ok
}

// IsReenrollError is exposed for main packages to switch on.
func IsReenrollError(err error) bool { return isReenroll(err) }

func (h *Heartbeater) tick(ctx context.Context) error {
	hb := proto.Heartbeat{
		DeviceID:  h.DeviceID,
		Timestamp: time.Now().UTC(),
		Version:   h.Version,
	}
	body, _ := json.Marshal(hb)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.ServerBase+"/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(h.Token))

	resp, err := h.Client.Do(req)
	if err != nil {
		return fmt.Errorf("transport: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusGone {
		return &reenrollError{inner: fmt.Errorf("server returned 410")}
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("heartbeat status %d", resp.StatusCode)
	}
	h.Logger.Debug("heartbeat sent")
	return nil
}
