package proto

import "time"

type Heartbeat struct {
	DeviceID  string    `json:"device_id"`
	Timestamp time.Time `json:"ts"`
	Version   string    `json:"version"`
}

type EnrollRequest struct {
	DeviceID string `json:"device_id"`
	Version  string `json:"version"`
}

type EnrollResponse struct {
	Token       []byte   `json:"token"`
	ServerPub   []byte   `json:"server_public_key"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type Device struct {
	ID            string    `json:"id"`
	TailnetName   string    `json:"tailnet_name"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
	Online        bool      `json:"online"`
	Version       string    `json:"version,omitempty"`
}
