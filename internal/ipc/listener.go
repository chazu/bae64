package ipc

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/internal/store"
	"github.com/chazu/bae64/proto"
)

// AppRegistration is the app-side payload to POST /register.
type AppRegistration struct {
	AppID       string                     `json:"app_id"`
	CallbackURL string                     `json:"callback_url"` // app's own loopback endpoint
	Capabilities []proto.CapabilityManifest `json:"capabilities"`
}

// Listener serves the local IPC API for apps on this device.
type Listener struct {
	Secret       string
	Capabilities *capability.Registry
	Stores       StoreSet
	Logger       *slog.Logger
	HTTPClient   *http.Client // for forwarding to app callback URLs

	// OnRegistry fires after any /register or /unregister so the daemon
	// can re-publish to bae64-server. May be nil during early bring-up.
	OnRegistry func()

	mu      sync.Mutex
	apps    map[string]string // app_id → callback_url
	listener net.Listener
}

// StoreSet is a small interface for the per-app store provider so callers
// can plug in test doubles. The shipper.AddStore counterpart lives in
// daemon main.
type StoreSet interface {
	GetOrOpen(appID string) (*store.Store, error)
}

func (l *Listener) Start(ctx context.Context) (port int, err error) {
	l.apps = make(map[string]string)
	if l.HTTPClient == nil {
		l.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("listen: %w", err)
	}
	l.listener = ln
	port = ln.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	mux.HandleFunc("POST /register", l.gated(l.handleRegister))
	mux.HandleFunc("POST /unregister", l.gated(l.handleUnregister))
	mux.HandleFunc("POST /event", l.gated(l.handleEvent))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			l.Logger.Error("ipc serve", "err", err)
		}
	}()
	return port, nil
}

func (l *Listener) gated(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(HeaderName)
		if subtle.ConstantTimeCompare([]byte(got), []byte(l.Secret)) != 1 {
			http.Error(w, "bad secret", http.StatusUnauthorized)
			return
		}
		fn(w, r)
	}
}

func (l *Listener) handleRegister(w http.ResponseWriter, r *http.Request) {
	var reg AppRegistration
	if err := json.NewDecoder(r.Body).Decode(&reg); err != nil {
		http.Error(w, "decode: "+err.Error(), http.StatusBadRequest)
		return
	}
	if reg.AppID == "" || reg.CallbackURL == "" {
		http.Error(w, "app_id and callback_url required", http.StatusBadRequest)
		return
	}

	// Ensure a store exists so the app can write events through /event.
	if _, err := l.Stores.GetOrOpen(reg.AppID); err != nil {
		http.Error(w, "open store: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Drop any prior registration of this app — manifests are ephemeral
	// and re-publishing replaces atomically.
	l.Capabilities.RemoveApp(reg.AppID)

	for _, m := range reg.Capabilities {
		switch m.Kind {
		case proto.KindCall, "":
			fwdURL := reg.CallbackURL + "/cap/" + m.Name
			call := l.makeCallForwarder(reg.AppID, fwdURL)
			m.Kind = proto.KindCall
			if err := l.Capabilities.AddApp(reg.AppID, m, call, nil); err != nil {
				l.Logger.Warn("add app cap", "app_id", reg.AppID, "name", m.Name, "err", err)
			}
		case proto.KindDownload:
			fwdURL := reg.CallbackURL + "/cap/" + m.Name
			dl := l.makeDownloadForwarder(reg.AppID, fwdURL)
			if err := l.Capabilities.AddApp(reg.AppID, m, nil, dl); err != nil {
				l.Logger.Warn("add app cap", "app_id", reg.AppID, "name", m.Name, "err", err)
			}
		default:
			l.Logger.Warn("unsupported kind in app cap", "kind", m.Kind, "name", m.Name)
		}
	}

	l.mu.Lock()
	l.apps[reg.AppID] = reg.CallbackURL
	l.mu.Unlock()

	l.Logger.Info("app registered",
		"app_id", reg.AppID,
		"capabilities", len(reg.Capabilities),
		"callback", reg.CallbackURL)

	if l.OnRegistry != nil {
		l.OnRegistry()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *Listener) handleUnregister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppID string `json:"app_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "decode: "+err.Error(), http.StatusBadRequest)
		return
	}
	n := l.Capabilities.RemoveApp(body.AppID)
	l.mu.Lock()
	delete(l.apps, body.AppID)
	l.mu.Unlock()
	l.Logger.Info("app unregistered", "app_id", body.AppID, "removed_caps", n)
	if l.OnRegistry != nil {
		l.OnRegistry()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *Listener) handleEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppID   string          `json:"app_id"`
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "decode: "+err.Error(), http.StatusBadRequest)
		return
	}
	if body.AppID == "" {
		http.Error(w, "app_id required", http.StatusBadRequest)
		return
	}
	st, err := l.Stores.GetOrOpen(body.AppID)
	if err != nil {
		http.Error(w, "open store: "+err.Error(), http.StatusInternalServerError)
		return
	}
	id, err := st.EnqueueDirect(r.Context(), body.Kind, body.Payload)
	if err != nil {
		http.Error(w, "enqueue: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"id": id})
}

func (l *Listener) makeCallForwarder(appID, fwdURL string) capability.CallFunc {
	return func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, fwdURL, bytes.NewReader(args))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := l.HTTPClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("forward to app %s: %w", appID, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("app %s returned %d: %s", appID, resp.StatusCode, string(body))
		}
		return body, nil
	}
}

func (l *Listener) makeDownloadForwarder(appID, fwdURL string) capability.DownloadFunc {
	return func(ctx context.Context, args json.RawMessage, w io.Writer) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, fwdURL, bytes.NewReader(args))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := l.HTTPClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("forward to app %s: %w", appID, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			return "", fmt.Errorf("app %s returned %d: %s", appID, resp.StatusCode, string(body))
		}
		ct := resp.Header.Get("Content-Type")
		if _, err := io.Copy(w, resp.Body); err != nil {
			return ct, err
		}
		return ct, nil
	}
}
