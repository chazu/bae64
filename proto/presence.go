package proto

import "time"

type PresenceUpdate struct {
	DeviceID    string    `json:"device_id"`
	Active      bool      `json:"active"`
	IdleSeconds int       `json:"idle_seconds"`
	Timestamp   time.Time `json:"ts"`
}

// SubscribeEvent is one frame of the server→subscriber SSE stream.
// Type discriminates between presence updates and (future) event firehose
// entries; subscribers filter by type.
type SubscribeEvent struct {
	Type     string         `json:"type"`              // "presence" | "device_offline" | ...
	Presence *PresenceUpdate `json:"presence,omitempty"`
	DeviceID string         `json:"device_id,omitempty"` // for device_offline
}
