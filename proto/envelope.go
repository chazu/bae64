// Package proto defines the wire types shared between bae64-server, bae64d,
// and any clients (CLI, apps). Anything that crosses an HTTP boundary in this
// system passes through types declared here.
package proto

import (
	"encoding/json"
	"time"
)

// Envelope is the request shape for every command and event in the system.
// The biscuit token authorizing the request travels in the
// `Authorization: Biscuit <base64>` header, never in the body.
type Envelope struct {
	RequestID       string          `json:"request_id"`
	ParentRequestID string          `json:"parent_request_id,omitempty"`
	OriginDevice    string          `json:"origin_device,omitempty"`
	TargetDevice    string          `json:"target_device"`
	Capability      string          `json:"capability"`
	Args            json.RawMessage `json:"args"`
	Deadline        time.Time       `json:"deadline"`
}

// Result is the response shape returned by bae64d for a `call`-kind capability.
// `download` and `stream` kinds bypass this and write bytes directly to the
// HTTP response body.
type Result struct {
	RequestID string          `json:"request_id"`
	OK        bool            `json:"ok"`
	Value     json.RawMessage `json:"value,omitempty"`
	Error     string          `json:"error,omitempty"`
}
