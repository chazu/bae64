package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"tailscale.com/client/tailscale/apitype"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxWhoIs
	ctxLogger
)

// RequestID returns the per-request ID injected by Middleware. Empty
// outside an HTTP handler.
func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(ctxRequestID).(string)
	return v
}

// Logger returns the per-request slog.Logger with request_id pre-attached.
// Falls back to slog.Default() outside a handler.
func Logger(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(ctxLogger).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// WhoIs returns the tailnet identity of the request's caller, if any.
func WhoIs(ctx context.Context) *apitype.WhoIsResponse {
	v, _ := ctx.Value(ctxWhoIs).(*apitype.WhoIsResponse)
	return v
}

func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type whoisLookup interface {
	WhoIs(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error)
}

// Middleware injects request ID, structured logger, and WhoIs result into
// each handler's context, and emits one access-log line per request.
func Middleware(base *slog.Logger, lc whoisLookup) func(http.Handler) http.Handler {
	if base == nil {
		base = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rid := newRequestID()

			who, _ := lc.WhoIs(r.Context(), r.RemoteAddr)
			caller := "unknown"
			if who != nil && who.Node != nil {
				caller = who.Node.Name
			}

			logger := base.With(
				slog.String("request_id", rid),
				slog.String("caller", caller),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
			)

			ctx := r.Context()
			ctx = context.WithValue(ctx, ctxRequestID, rid)
			ctx = context.WithValue(ctx, ctxWhoIs, who)
			ctx = context.WithValue(ctx, ctxLogger, logger)

			rw := &statusRecorder{ResponseWriter: w, status: 200}
			next.ServeHTTP(rw, r.WithContext(ctx))

			logger.Info("http",
				slog.Int("status", rw.status),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Flush forwards to the underlying ResponseWriter so SSE handlers (e.g.
// /chat, /subscribe) can stream chunks. Without this passthrough,
// http.Flusher type assertions on the wrapped writer fail.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
