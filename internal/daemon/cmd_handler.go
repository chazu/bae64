// Package daemon contains bae64d-specific HTTP handlers, the enrollment
// helper, and the heartbeat goroutine.
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/chazu/bae64/internal/auth"
	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/internal/transport"
	"github.com/chazu/bae64/proto"
)

type CmdHandler struct {
	DeviceID     string
	Verifier     *auth.Verifier
	Capabilities *capability.Registry
}

// ServeHTTP runs the requested capability after verifying the token grants
// it for this device. Biscuit middleware has already verified the
// signature; here we enforce capability-level authorization, schema-validate
// args, and dispatch by manifest kind.
func (h *CmdHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := transport.Logger(r.Context())

	var env proto.Envelope
	if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
		http.Error(w, "decode envelope: "+err.Error(), http.StatusBadRequest)
		return
	}
	if env.TargetDevice != "" && env.TargetDevice != h.DeviceID {
		http.Error(w, "wrong target_device", http.StatusBadRequest)
		return
	}
	if env.Capability == "" {
		http.Error(w, "capability required", http.StatusBadRequest)
		return
	}

	tok, _ := auth.TokenFromContext(r.Context())
	if err := h.Verifier.Authorize(tok, h.DeviceID, env.Capability); err != nil {
		log.Warn("authz denied", "capability", env.Capability, "err", err)
		http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
		return
	}

	entry, ok := h.Capabilities.Get(env.Capability)
	if !ok {
		http.Error(w, "unknown capability", http.StatusNotFound)
		return
	}
	if err := entry.Validate(env.Args); err != nil {
		http.Error(w, "args: "+err.Error(), http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	if !env.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, env.Deadline)
		defer cancel()
	}

	start := time.Now()
	switch entry.Manifest.Kind {
	case proto.KindCall:
		value, err := entry.Call(ctx, env.Args)
		w.Header().Set("Content-Type", "application/json")
		res := proto.Result{RequestID: env.RequestID}
		if err != nil {
			res.OK = false
			res.Error = err.Error()
			log.Warn("capability error",
				"capability", env.Capability, "duration_ms", time.Since(start).Milliseconds(), "err", err)
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			res.OK = true
			res.Value = value
			log.Info("capability ok",
				"capability", env.Capability, "duration_ms", time.Since(start).Milliseconds())
		}
		_ = json.NewEncoder(w).Encode(res)

	case proto.KindDownload:
		// Buffer so we can choose status before writing the body. Fine for
		// screenshots; if a future download needs streaming, switch this
		// branch to direct chunked writes.
		var buf bytes.Buffer
		contentType, err := entry.Download(ctx, env.Args, &buf)
		if err != nil {
			log.Warn("capability error",
				"capability", env.Capability, "duration_ms", time.Since(start).Milliseconds(), "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Bae64-Request-Id", env.RequestID)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
		log.Info("capability ok",
			"capability", env.Capability,
			"bytes", buf.Len(),
			"duration_ms", time.Since(start).Milliseconds())

	default:
		http.Error(w, "kind not supported in M3: "+string(entry.Manifest.Kind),
			http.StatusNotImplemented)
	}
}

func (h *CmdHandler) Routes(verifier *auth.Verifier) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mw := auth.Middleware(verifier)
	mux.Handle("POST /cmd", mw(h))
	return mux
}
