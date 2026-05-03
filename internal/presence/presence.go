// Package presence provides per-OS active/idle detection. Implementations
// live in build-tagged files; this file declares the shared interface and
// types.
package presence

import "time"

// Snapshot is a moment-in-time presence reading from one device.
type Snapshot struct {
	DeviceID    string    `json:"device_id"`
	Active      bool      `json:"active"`
	IdleSeconds int       `json:"idle_seconds"`
	Timestamp   time.Time `json:"ts"`
}

// Source returns the current idle time of the user on this host.
type Source interface {
	// IdleSeconds returns how many seconds since the last user input event
	// (mouse, keyboard). Errors are returned for genuine probe failures, not
	// for "user is active" — a user that just typed should return 0.
	IdleSeconds() (int, error)
}

// ActiveThreshold is the boundary between "active" and "not active." A user
// who has been idle for less than this is considered the foreground user
// of this machine.
const ActiveThreshold = 120 * time.Second

// SnapshotFrom polls Source and returns a Snapshot, applying ActiveThreshold.
func SnapshotFrom(s Source, deviceID string) (Snapshot, error) {
	idle, err := s.IdleSeconds()
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		DeviceID:    deviceID,
		Active:      time.Duration(idle)*time.Second < ActiveThreshold,
		IdleSeconds: idle,
		Timestamp:   time.Now().UTC(),
	}, nil
}
