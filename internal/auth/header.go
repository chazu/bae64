package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

type ctxKey int

const ctxToken ctxKey = iota

// HeaderName is the HTTP header carrying the biscuit token. Format:
// `Authorization: Biscuit <base64-token>`.
const HeaderName = "Authorization"

const HeaderPrefix = "Biscuit "

func TokenFromContext(ctx context.Context) ([]byte, bool) {
	t, ok := ctx.Value(ctxToken).([]byte)
	return t, ok
}

// Middleware extracts the biscuit token from the Authorization header,
// verifies its signature, and injects the raw token bytes into context.
// Capability-level authorization happens in the handler, after the
// envelope is parsed and the requested capability is known.
//
// On a missing or malformed header / bad signature the handler returns
// 401 and never invokes `next`.
func Middleware(v *Verifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := r.Header.Get(HeaderName)
			if !strings.HasPrefix(raw, HeaderPrefix) {
				http.Error(w, "missing biscuit", http.StatusUnauthorized)
				return
			}
			tokB64 := strings.TrimPrefix(raw, HeaderPrefix)
			tok, err := base64.StdEncoding.DecodeString(tokB64)
			if err != nil {
				http.Error(w, fmt.Sprintf("decode biscuit: %v", err), http.StatusUnauthorized)
				return
			}
			if _, err := v.Parse(tok); err != nil {
				http.Error(w, fmt.Sprintf("invalid biscuit: %v", err), http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), ctxToken, tok)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// EncodeHeader formats a token for the Authorization header.
func EncodeHeader(token []byte) string {
	return HeaderPrefix + base64.StdEncoding.EncodeToString(token)
}
