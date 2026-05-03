package server

import (
	"sort"
	"sync"

	"github.com/chazu/bae64/proto"
)

// CapabilityMap holds the live, per-device capability registry. Entries
// are ephemeral — a device drops off when it goes offline; daemons
// re-publish on (re)connect.
type CapabilityMap struct {
	mu  sync.RWMutex
	by  map[string][]proto.CapabilityManifest
}

func NewCapabilityMap() *CapabilityMap {
	return &CapabilityMap{by: make(map[string][]proto.CapabilityManifest)}
}

func (c *CapabilityMap) Set(deviceID string, caps []proto.CapabilityManifest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.by[deviceID] = caps
}

func (c *CapabilityMap) Drop(deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.by, deviceID)
}

func (c *CapabilityMap) Get(deviceID string) ([]proto.CapabilityManifest, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.by[deviceID]
	return v, ok
}

// Snapshot returns the full fleet view, sorted by device id. Used by the
// agent to build its tool list and by operators introspecting state.
func (c *CapabilityMap) Snapshot() []proto.DeviceCapabilities {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]proto.DeviceCapabilities, 0, len(c.by))
	for id, caps := range c.by {
		out = append(out, proto.DeviceCapabilities{DeviceID: id, Capabilities: caps})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// DevicesForCapability returns the device IDs that currently report
// hosting `name`.
func (c *CapabilityMap) DevicesForCapability(name string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []string
	for id, caps := range c.by {
		for _, m := range caps {
			if m.Name == name {
				out = append(out, id)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
