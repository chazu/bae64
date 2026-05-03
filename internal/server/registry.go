// Package server contains bae64-server-specific HTTP handlers and the
// in-memory device registry. The registry is snapshotted to disk on
// shutdown and at heartbeat intervals so a restart resumes warm.
package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/chazu/bae64/proto"
)

// OfflineAfter is how long without a heartbeat before a device is marked offline.
const OfflineAfter = 45 * time.Second

type Registry struct {
	mu       sync.RWMutex
	devices  map[string]*proto.Device
	snapshot string // path
}

func NewRegistry(stateDir string) (*Registry, error) {
	r := &Registry{
		devices:  make(map[string]*proto.Device),
		snapshot: filepath.Join(stateDir, "devices.json"),
	}
	if err := r.loadSnapshot(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) loadSnapshot() error {
	b, err := os.ReadFile(r.snapshot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var devs []*proto.Device
	if err := json.Unmarshal(b, &devs); err != nil {
		return err
	}
	for _, d := range devs {
		// devices loaded from disk start offline until we hear from them.
		d.Online = false
		r.devices[d.ID] = d
	}
	return nil
}

func (r *Registry) SaveSnapshot() error {
	r.mu.RLock()
	devs := make([]*proto.Device, 0, len(r.devices))
	for _, d := range r.devices {
		devs = append(devs, d)
	}
	r.mu.RUnlock()
	sort.Slice(devs, func(i, j int) bool { return devs[i].ID < devs[j].ID })
	b, err := json.MarshalIndent(devs, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.snapshot + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.snapshot)
}

// Upsert records a device on enrollment or first heartbeat.
func (r *Registry) Upsert(d *proto.Device) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d.Online = true
	r.devices[d.ID] = d
}

// Heartbeat updates LastHeartbeat; returns false if the device is unknown.
func (r *Registry) Heartbeat(id string, ts time.Time, version string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[id]
	if !ok {
		return false
	}
	d.LastHeartbeat = ts
	d.Online = true
	if version != "" {
		d.Version = version
	}
	return true
}

func (r *Registry) Get(id string) (*proto.Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	if !ok {
		return nil, false
	}
	cp := *d
	return &cp, true
}

func (r *Registry) List() []proto.Device {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]proto.Device, 0, len(r.devices))
	for _, d := range r.devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SweepOffline marks devices offline whose last heartbeat is older than the
// threshold. Returns the IDs that flipped to offline this sweep.
func (r *Registry) SweepOffline(now time.Time) []string {
	var flipped []string
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.devices {
		if !d.Online {
			continue
		}
		if now.Sub(d.LastHeartbeat) > OfflineAfter {
			d.Online = false
			flipped = append(flipped, d.ID)
		}
	}
	return flipped
}
