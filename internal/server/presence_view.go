package server

import (
	"sort"
	"sync"
	"time"

	"github.com/chazu/bae64/proto"
)

// PresenceView holds the server's read model of every device's last reported
// presence. Updates fan out to subscribers (the agent in M3, future UI).
type PresenceView struct {
	mu      sync.RWMutex
	state   map[string]proto.PresenceUpdate
	subs    map[chan proto.SubscribeEvent]struct{}
	bufSize int
}

func NewPresenceView() *PresenceView {
	return &PresenceView{
		state:   make(map[string]proto.PresenceUpdate),
		subs:    make(map[chan proto.SubscribeEvent]struct{}),
		bufSize: 32,
	}
}

func (v *PresenceView) Update(p proto.PresenceUpdate) {
	v.mu.Lock()
	v.state[p.DeviceID] = p
	subs := make([]chan proto.SubscribeEvent, 0, len(v.subs))
	for c := range v.subs {
		subs = append(subs, c)
	}
	v.mu.Unlock()

	ev := proto.SubscribeEvent{Type: "presence", Presence: &p}
	for _, c := range subs {
		select {
		case c <- ev:
		default:
			// Slow subscriber; drop. Subscribers must be tolerant.
		}
	}
}

// EmitDeviceOffline notifies subscribers a device went offline. Called by
// the heartbeat sweeper. Does not affect presence state — caller may also
// remove the device's entry if they want.
func (v *PresenceView) EmitDeviceOffline(deviceID string) {
	v.mu.RLock()
	subs := make([]chan proto.SubscribeEvent, 0, len(v.subs))
	for c := range v.subs {
		subs = append(subs, c)
	}
	v.mu.RUnlock()

	ev := proto.SubscribeEvent{Type: "device_offline", DeviceID: deviceID}
	for _, c := range subs {
		select {
		case c <- ev:
		default:
		}
	}
}

func (v *PresenceView) Get(deviceID string) (proto.PresenceUpdate, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	p, ok := v.state[deviceID]
	return p, ok
}

// Active returns device IDs marked active, sorted most-recently-active first.
func (v *PresenceView) Active() []string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	type pair struct {
		id string
		ts time.Time
	}
	var ps []pair
	for id, p := range v.state {
		if p.Active {
			ps = append(ps, pair{id, p.Timestamp})
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].ts.After(ps[j].ts) })
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.id
	}
	return out
}

// MostRecentlyActive returns the device most recently marked active, or
// empty string if no device is currently active.
func (v *PresenceView) MostRecentlyActive() string {
	a := v.Active()
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

// Subscribe returns a channel of events. Caller must call the returned
// cancel func when done. The channel is buffered; if the consumer falls
// behind, events are dropped (the producer never blocks).
func (v *PresenceView) Subscribe() (<-chan proto.SubscribeEvent, func()) {
	ch := make(chan proto.SubscribeEvent, v.bufSize)
	v.mu.Lock()
	v.subs[ch] = struct{}{}
	v.mu.Unlock()
	cancel := func() {
		v.mu.Lock()
		delete(v.subs, ch)
		v.mu.Unlock()
		close(ch)
	}
	return ch, cancel
}

// Snapshot returns the current full presence state. Used to bootstrap a
// new subscriber.
func (v *PresenceView) Snapshot() []proto.PresenceUpdate {
	v.mu.RLock()
	defer v.mu.RUnlock()
	out := make([]proto.PresenceUpdate, 0, len(v.state))
	for _, p := range v.state {
		out = append(out, p)
	}
	return out
}
