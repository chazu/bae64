// Package ipc is bae64d's local app-facing surface. Apps connect to the
// daemon over loopback TCP, authenticated by a per-boot shared secret.
//
// Loopback + secret > unix sockets here only because we want one code path
// that works identically on Windows and Unix without build tags. Windows
// 10+ supports AF_UNIX, so we can swap later if there's a reason.
package ipc

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
)

const (
	SecretFile  = "local.secret"
	PortFile    = "local.port"
	HeaderName  = "X-Bae64-Secret"
)

// GenerateAndPersistSecret creates a fresh per-boot secret and writes it
// mode 0600 alongside the port file. Returns the secret string (base64).
func GenerateAndPersistSecret(stateDir string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	s := base64.StdEncoding.EncodeToString(b[:])
	if err := os.WriteFile(filepath.Join(stateDir, SecretFile), []byte(s), 0o600); err != nil {
		return "", fmt.Errorf("write secret: %w", err)
	}
	return s, nil
}

// WritePortFile records the listener's port so apps can find us.
func WritePortFile(stateDir string, port int) error {
	return os.WriteFile(filepath.Join(stateDir, PortFile),
		[]byte(fmt.Sprintf("%d\n", port)), 0o644)
}

// ReadPortAndSecret is the app-side helper.
func ReadPortAndSecret(stateDir string) (port int, secret string, err error) {
	pb, err := os.ReadFile(filepath.Join(stateDir, PortFile))
	if err != nil {
		return 0, "", fmt.Errorf("read port file: %w", err)
	}
	if _, err := fmt.Sscanf(string(pb), "%d", &port); err != nil {
		return 0, "", fmt.Errorf("parse port: %w", err)
	}
	sb, err := os.ReadFile(filepath.Join(stateDir, SecretFile))
	if err != nil {
		return 0, "", fmt.Errorf("read secret file: %w", err)
	}
	return port, string(sb), nil
}
