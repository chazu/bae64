package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/chazu/bae64/internal/agent"
	"github.com/chazu/bae64/internal/transport"
	"github.com/chazu/bae64/proto"
)

// ChatRequest is the body of POST /chat.
type ChatRequest struct {
	Message      string `json:"message"`
	Channel      string `json:"channel"`       // "cli", future "telegram", etc.
	ChannelUser  string `json:"channel_user"`  // tailnet identity for cli; channel-native id elsewhere
	OriginDevice string `json:"origin_device"` // device the user typed from; "" for non-device channels
}

// ChatHandler holds the agent + the dispatcher in-process bridge.
type ChatHandler struct {
	Agent *agent.Agent
}

func (h *ChatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var req ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "decode body: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Message == "" {
		http.Error(w, "message required", http.StatusBadRequest)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Per-request context limits agent runtime; honor client disconnect.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	chunks := make(chan agent.OutboundChunk, 16)
	go func() {
		defer close(chunks)
		err := h.Agent.Run(ctx, agent.Inbound{
			Message:      req.Message,
			OriginDevice: req.OriginDevice,
		}, chunks)
		if err != nil {
			log.Warn("agent run", "err", err)
		}
	}()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ch, ok := <-chunks:
			if !ok {
				return
			}
			if !writeSSE(w, ch.Type, ch) {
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

// fleetView is the FleetView impl backed by Server's in-memory state.
type fleetView struct{ s *Server }

func (f *fleetView) Capabilities() []proto.DeviceCapabilities {
	return f.s.Capabilities.Snapshot()
}

func (f *fleetView) OnlineDevices() []string {
	out := []string{}
	for _, d := range f.s.Registry.List() {
		if d.Online {
			out = append(out, d.ID)
		}
	}
	return out
}

// FleetView returns an agent.FleetView wired to this Server.
func (s *Server) FleetView() agent.FleetView {
	return &fleetView{s: s}
}

// dispatcher adapts Server.DispatchInternal to the agent.Dispatcher interface.
type dispatcher struct{ s *Server }

func (d *dispatcher) Dispatch(ctx context.Context, env proto.Envelope) (proto.Result, error) {
	return d.s.DispatchInternal(ctx, env)
}

func (s *Server) Dispatcher() agent.Dispatcher { return &dispatcher{s: s} }
