package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/transport"
	"github.com/chazu/bae64/proto"
)

// CapHeartbeat is the implicit capability required to send heartbeats.
// CapPresence guards POST /presence. CapEvents guards POST /events. All
// three are infrastructure-level, not user-callable — daemons just always
// have them.
const (
	CapHeartbeat = "bae64.heartbeat"
	CapPresence  = "bae64.presence"
	CapEvents    = "bae64.events"
	CapPublish   = "bae64.publish_capabilities"
)

// BuiltinCapabilities is the hardcoded capability set granted to every
// daemon at enrollment. M3 will derive this from each daemon's actual
// registry; for now it's a fixed list covering everything bae64d ships.
var BuiltinCapabilities = []string{
	"bae64.open_url",
	"bae64.notify",
	"bae64.clipboard_set",
	"bae64.clipboard_get",
	"bae64.reveal_file",
	"bae64.capture_screenshot",
	CapHeartbeat,
	CapPresence,
	CapEvents,
	CapPublish,
}

// TokenTTL is the duration of tokens minted at enrollment time. Generous in
// M1 so clock skew doesn't surface as a debug rabbit hole.
const TokenTTL = 24 * time.Hour

// DispatchTimeout caps how long /dispatch will wait for a daemon to respond
// to /cmd. Built-in capabilities all complete quickly; raise this if a
// future capability needs longer.
const DispatchTimeout = 30 * time.Second

type Server struct {
	Registry     *Registry
	Presence     *PresenceView
	Capabilities *CapabilityMap
	Issuer       *auth.Issuer
	Verifier     *auth.Verifier

	// Chat is set when the server has agent capabilities. Nil disables /chat.
	Chat *ChatHandler

	// PublicKey is served verbatim over /server-public.key so daemons
	// can fetch the verification key during enrollment.
	PublicKey []byte

	// HTTPClient is used to dial bae64d's /cmd endpoint over the tailnet.
	HTTPClient *http.Client

	// CmdURLFor returns the absolute URL of a device's /cmd endpoint. In
	// production this resolves to https://<device-id>.<tailnet>/cmd.
	CmdURLFor func(deviceID string) string
}

// HandleEnroll authenticates the caller via tailnet identity (WhoIs in the
// request context) and mints an initial biscuit token. The daemon writes
// the token to disk and uses it for all subsequent calls.
func (s *Server) HandleEnroll(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())
	who := transport.WhoIs(r.Context())
	if who == nil || who.Node == nil {
		http.Error(w, "no tailnet identity", http.StatusUnauthorized)
		return
	}

	var req proto.EnrollRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.DeviceID == "" {
		http.Error(w, "device_id required", http.StatusBadRequest)
		return
	}

	// Sanity check: device_id should match the tailnet hostname.
	// We don't reject mismatches in M1 (operators may use friendlier IDs)
	// but log so a real divergence is visible.
	if who.Node.Name != req.DeviceID && who.Node.Name != req.DeviceID+"." {
		log.Warn("enroll: device_id != tailnet name",
			"device_id", req.DeviceID, "tailnet_name", who.Node.Name)
	}

	tok, err := s.Issuer.IssueDeviceToken(req.DeviceID, BuiltinCapabilities, TokenTTL)
	if err != nil {
		log.Error("issue token", "err", err)
		http.Error(w, "issue token", http.StatusInternalServerError)
		return
	}

	now := time.Now().UTC()
	s.Registry.Upsert(&proto.Device{
		ID:            req.DeviceID,
		TailnetName:   who.Node.Name,
		LastHeartbeat: now,
		Online:        true,
		Version:       req.Version,
	})

	resp := proto.EnrollResponse{
		Token:     tok,
		IssuedAt:  now,
		ExpiresAt: now.Add(TokenTTL),
	}
	writeJSON(w, http.StatusOK, resp)
	log.Info("enrolled", "device_id", req.DeviceID, "ttl", TokenTTL)
}

func (s *Server) HandleHeartbeat(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var hb proto.Heartbeat
	if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if hb.DeviceID == "" {
		http.Error(w, "device_id required", http.StatusBadRequest)
		return
	}

	tok, _ := auth.TokenFromContext(r.Context())
	if err := s.Verifier.Authorize(tok, hb.DeviceID, CapHeartbeat); err != nil {
		log.Warn("heartbeat authz denied", "device_id", hb.DeviceID, "err", err)
		http.Error(w, "unauthorized for device", http.StatusForbidden)
		return
	}

	if !s.Registry.Heartbeat(hb.DeviceID, time.Now().UTC(), hb.Version) {
		// Unknown device — re-enroll.
		http.Error(w, "unknown device, re-enroll", http.StatusGone)
		return
	}
	log.Debug("heartbeat", "device_id", hb.DeviceID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) HandleDevices(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Registry.List())
}

// HandleCapabilities accepts a daemon's published capability manifest list
// and stores it under the calling device. The token must grant CapPublish.
func (s *Server) HandleCapabilities(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var dc proto.DeviceCapabilities
	if err := json.NewDecoder(r.Body).Decode(&dc); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if dc.DeviceID == "" {
		http.Error(w, "device_id required", http.StatusBadRequest)
		return
	}
	tok, _ := auth.TokenFromContext(r.Context())
	if err := s.Verifier.Authorize(tok, dc.DeviceID, CapPublish); err != nil {
		log.Warn("publish capabilities authz denied", "device_id", dc.DeviceID, "err", err)
		http.Error(w, "unauthorized", http.StatusForbidden)
		return
	}
	s.Capabilities.Set(dc.DeviceID, dc.Capabilities)
	log.Info("capabilities published", "device_id", dc.DeviceID, "count", len(dc.Capabilities))
	w.WriteHeader(http.StatusNoContent)
}

// HandleListCapabilities returns the fleet-wide capability map. Tailnet-ACL
// gated only.
func (s *Server) HandleListCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Capabilities.Snapshot())
}

// HandleEvents accepts an outbox batch from a daemon. M2 just logs them
// and ACKs; M3+ will fan them out to subscribers and persist a server-side
// view. The token must grant CapEvents and the calling tailnet identity is
// trusted to honestly report which app the events came from.
func (s *Server) HandleEvents(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())
	who := transport.WhoIs(r.Context())

	var batch proto.EventBatch
	if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if batch.AppID == "" {
		http.Error(w, "app_id required", http.StatusBadRequest)
		return
	}

	deviceID := ""
	if who != nil && who.Node != nil {
		deviceID = who.Node.Name
	}
	tok, _ := auth.TokenFromContext(r.Context())
	if err := s.Verifier.Authorize(tok, deviceID, CapEvents); err != nil {
		// Fall back to attempting authorization against the registry — the
		// tailnet name may not match the device_id.
		matched := false
		for _, d := range s.Registry.List() {
			if err := s.Verifier.Authorize(tok, d.ID, CapEvents); err == nil {
				deviceID = d.ID
				matched = true
				break
			}
		}
		if !matched {
			log.Warn("events authz denied", "err", err)
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
	}

	log.Info("events received",
		slog.String("device_id", deviceID),
		slog.String("app_id", batch.AppID),
		slog.Int("count", len(batch.Events)))
	for _, ev := range batch.Events {
		log.Debug("event",
			slog.String("device_id", deviceID),
			slog.String("app_id", batch.AppID),
			slog.String("kind", ev.Kind),
			slog.String("payload", string(ev.Payload)))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) HandlePresence(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var p proto.PresenceUpdate
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if p.DeviceID == "" {
		http.Error(w, "device_id required", http.StatusBadRequest)
		return
	}

	tok, _ := auth.TokenFromContext(r.Context())
	if err := s.Verifier.Authorize(tok, p.DeviceID, CapPresence); err != nil {
		log.Warn("presence authz denied", "device_id", p.DeviceID, "err", err)
		http.Error(w, "unauthorized", http.StatusForbidden)
		return
	}
	if p.Timestamp.IsZero() {
		p.Timestamp = time.Now().UTC()
	}
	s.Presence.Update(p)
	log.Debug("presence", "device_id", p.DeviceID, "active", p.Active, "idle_s", p.IdleSeconds)
	w.WriteHeader(http.StatusNoContent)
}

// HandleSubscribe streams presence and event updates as Server-Sent Events.
// Tailnet-ACL-gated only in M2 (no biscuit) — same access policy as
// /devices and /dispatch. The first event sent is a snapshot of current
// presence so subscribers don't have to wait for a change to know the
// initial state.
func (s *Server) HandleSubscribe(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	ch, cancel := s.Presence.Subscribe()
	defer cancel()

	// Initial snapshot.
	for _, p := range s.Presence.Snapshot() {
		ev := proto.SubscribeEvent{Type: "presence", Presence: &p}
		if !writeSSE(w, "presence", ev) {
			return
		}
	}
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			log.Debug("subscriber disconnected")
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !writeSSE(w, ev.Type, ev) {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// writeSSE writes a single named SSE frame. Returns false on write error.
func writeSSE(w http.ResponseWriter, event string, v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if _, err := w.Write([]byte("event: " + event + "\n")); err != nil {
		return false
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		return false
	}
	if _, err := w.Write(b); err != nil {
		return false
	}
	_, err = w.Write([]byte("\n\n"))
	return err == nil
}

// DispatchInternal is the non-HTTP entry point used by the agent (and any
// future in-process caller). It performs the same routing, attenuation,
// and forwarding the HTTP path does, returning the daemon's parsed Result.
//
// For download-kind capabilities the response body is base64-encoded into
// Result.Value with a `_content_type` field — the agent flow only needs
// JSON-shaped tool results. HTTP callers that want raw bytes use the
// HandleDispatch path.
func (s *Server) DispatchInternal(ctx context.Context, env proto.Envelope) (proto.Result, error) {
	if env.Capability == "" {
		return proto.Result{}, fmt.Errorf("capability required")
	}
	target := PickTarget(env, s.Presence)
	if target == "" {
		return proto.Result{}, fmt.Errorf("no target_device, no origin_device, and no active device known")
	}
	env.TargetDevice = target
	if env.RequestID == "" {
		env.RequestID = newRequestID()
	}
	if env.Deadline.IsZero() {
		env.Deadline = time.Now().Add(DispatchTimeout)
	}
	dev, ok := s.Registry.Get(env.TargetDevice)
	if !ok {
		return proto.Result{}, fmt.Errorf("unknown target_device %s", env.TargetDevice)
	}
	if !dev.Online {
		return proto.Result{}, fmt.Errorf("target_device %s offline", env.TargetDevice)
	}

	tok, err := s.mintAttenuated(env.TargetDevice, env.Capability)
	if err != nil {
		return proto.Result{}, err
	}

	body, _ := json.Marshal(env)
	cmdURL := s.CmdURLFor(env.TargetDevice)

	cctx, cancel := context.WithTimeout(ctx, DispatchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, cmdURL, bytes.NewReader(body))
	if err != nil {
		return proto.Result{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(tok))

	resp, err := s.HTTPClient.Do(req)
	if err != nil {
		return proto.Result{}, fmt.Errorf("dispatch: %w", err)
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 300 {
		return proto.Result{
			RequestID: env.RequestID,
			OK:        false,
			Error:     fmt.Sprintf("daemon %d: %s", resp.StatusCode, string(respBody)),
		}, nil
	}

	if strings.HasPrefix(ct, "application/json") {
		var res proto.Result
		if err := json.Unmarshal(respBody, &res); err != nil {
			return proto.Result{}, fmt.Errorf("decode result: %w", err)
		}
		return res, nil
	}
	// Download kinds — fold raw bytes into Result.Value as a JSON envelope.
	val, _ := json.Marshal(map[string]any{
		"_content_type": ct,
		"_size":         len(respBody),
		// Skip including the bytes inline — too large for tool_result. The
		// agent prompt should describe this limitation; raw access goes
		// through the HTTP /dispatch path.
		"_note": "binary content omitted from tool result; fetch via /dispatch HTTP endpoint",
	})
	return proto.Result{RequestID: env.RequestID, OK: true, Value: val}, nil
}

// mintAttenuated mints a fresh broad token for `device` and attenuates it
// down to the single capability `cap`.
func (s *Server) mintAttenuated(device, cap string) ([]byte, error) {
	broad, err := s.Issuer.IssueDeviceToken(device, BuiltinCapabilities, TokenTTL)
	if err != nil {
		return nil, fmt.Errorf("issue broad token: %w", err)
	}
	return auth.Attenuate(broad, []string{cap}, DispatchTimeout)
}

// HandleDispatch is the operator-facing endpoint: accepts an Envelope and
// forwards the command to the target device's /cmd endpoint. The forwarded
// request carries a token attenuated from a freshly-minted broad token so
// the daemon-side authorization can only succeed for the requested
// capability.
//
// M1/M2: tailnet ACL gates this endpoint; no biscuit on the operator side.
func (s *Server) HandleDispatch(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var env proto.Envelope
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if env.Capability == "" {
		http.Error(w, "capability required", http.StatusBadRequest)
		return
	}

	target := PickTarget(env, s.Presence)
	if target == "" {
		http.Error(w, "no target_device, no origin_device, and no active device known", http.StatusBadRequest)
		return
	}
	env.TargetDevice = target

	if env.RequestID == "" {
		env.RequestID = newRequestID()
	}
	if env.Deadline.IsZero() {
		env.Deadline = time.Now().Add(DispatchTimeout)
	}

	dev, ok := s.Registry.Get(env.TargetDevice)
	if !ok {
		http.Error(w, "unknown target_device", http.StatusNotFound)
		return
	}
	if !dev.Online {
		http.Error(w, "target_device offline", http.StatusServiceUnavailable)
		return
	}

	tok, err := s.mintAttenuated(env.TargetDevice, env.Capability)
	if err != nil {
		log.Error("attenuate", "err", err)
		http.Error(w, "attenuate", http.StatusInternalServerError)
		return
	}

	body, _ := json.Marshal(env)
	cmdURL := s.CmdURLFor(env.TargetDevice)

	ctx, cancel := context.WithTimeout(r.Context(), DispatchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmdURL, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "build request: "+err.Error(), http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderName, auth.EncodeHeader(tok))

	log.Info("dispatch", "target", env.TargetDevice, "capability", env.Capability,
		"request_id", env.RequestID, "url", cmdURL)

	resp, err := s.HTTPClient.Do(req)
	if err != nil {
		log.Error("dispatch transport", "err", err)
		http.Error(w, "dispatch failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	_, copyErr := io.Copy(w, resp.Body)
	if copyErr != nil && !errors.Is(copyErr, context.Canceled) {
		log.Warn("copy dispatch response", "err", copyErr)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /server-public.key", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(s.PublicKey)
	})

	// Tailnet-ACL-gated, no biscuit (operator-facing or first contact).
	mux.HandleFunc("POST /enroll", s.HandleEnroll)
	mux.HandleFunc("GET /devices", s.HandleDevices)
	mux.HandleFunc("POST /dispatch", s.HandleDispatch)
	mux.HandleFunc("GET /subscribe", s.HandleSubscribe)
	mux.HandleFunc("GET /capabilities", s.HandleListCapabilities)
	if s.Chat != nil {
		mux.Handle("POST /chat", s.Chat)
	}

	// Biscuit-gated.
	mw := auth.Middleware(s.Verifier)
	mux.Handle("POST /heartbeat", mw(http.HandlerFunc(s.HandleHeartbeat)))
	mux.Handle("POST /presence", mw(http.HandlerFunc(s.HandlePresence)))
	mux.Handle("POST /events", mw(http.HandlerFunc(s.HandleEvents)))
	mux.Handle("POST /capabilities", mw(http.HandlerFunc(s.HandleCapabilities)))

	return mux
}

