package proto

import "encoding/json"

// CapabilityKind describes the transport shape of a capability invocation.
// It is independent of authorization — the biscuit token grants
// `capability(<name>)` regardless of kind.
type CapabilityKind string

const (
	// KindCall: JSON args in, JSON result out. The 90% case.
	KindCall CapabilityKind = "call"

	// KindDownload: JSON args in, raw bytes out (HTTP response body).
	// Args travel in the request body alongside an X-Bae64-Args header
	// indicating where the JSON ends, OR — in our wire — args are JSON
	// in the request body and the response body is raw bytes whose
	// Content-Type is set by the handler.
	KindDownload CapabilityKind = "download"

	// KindUpload: JSON args + raw bytes in request body, JSON result out.
	// Reserved; not implemented in M3.
	KindUpload CapabilityKind = "upload"

	// KindStream: JSON args in, chunked / SSE stream out.
	// Reserved; not implemented in M3.
	KindStream CapabilityKind = "stream"

	// KindBidi: WebSocket bidirectional. Reserved; not implemented in M3.
	KindBidi CapabilityKind = "bidi"
)

// CapabilityManifest is what apps publish at registration and what the
// agent reads when picking tools.
type CapabilityManifest struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Kind         CapabilityKind  `json:"kind"`
	ArgsSchema   json.RawMessage `json:"args_schema"`
	ResultSchema json.RawMessage `json:"result_schema,omitempty"`
}

// AppManifest is what bae64d sends to bae64-server, declaring the
// capabilities currently available on this device.
type AppManifest struct {
	AppID        string               `json:"app_id"`
	Capabilities []CapabilityManifest `json:"capabilities"`
}

// DeviceCapabilities is the server's per-device aggregated view: the
// union of all currently-registered apps' manifests on that device,
// including the daemon's own builtin set.
type DeviceCapabilities struct {
	DeviceID     string               `json:"device_id"`
	Capabilities []CapabilityManifest `json:"capabilities"`
}
