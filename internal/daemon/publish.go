package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

// CapabilityPublisher pushes the daemon's current capability list to
// bae64-server. Coalescing: triggered changes within the debounce window
// merge into one publish.
type CapabilityPublisher struct {
	Client     *http.Client
	ServerBase string
	DeviceID   string
	Token      []byte
	Caps       *capability.Registry

	mu       sync.Mutex
	pending  bool
	cooldown time.Duration
}

func (p *CapabilityPublisher) Trigger(ctx context.Context) {
	p.mu.Lock()
	if p.pending {
		p.mu.Unlock()
		return
	}
	p.pending = true
	p.mu.Unlock()

	go func() {
		time.Sleep(500 * time.Millisecond) // debounce
		p.mu.Lock()
		p.pending = false
		p.mu.Unlock()
		_ = p.publish(ctx)
	}()
}

func (p *CapabilityPublisher) publish(ctx context.Context) error {
	body, _ := json.Marshal(proto.DeviceCapabilities{
		DeviceID:     p.DeviceID,
		Capabilities: p.Caps.Manifests(),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.ServerBase+"/capabilities", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(p.Token))

	resp, err := p.Client.Do(req)
	if err != nil {
		return fmt.Errorf("publish caps: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("publish caps status %d", resp.StatusCode)
	}
	return nil
}

// PublishOnce sends an immediate, non-debounced publish — used at startup
// after enrollment so the server has the initial capability list.
func (p *CapabilityPublisher) PublishOnce(ctx context.Context) error {
	return p.publish(ctx)
}
