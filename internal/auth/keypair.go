// Package auth handles biscuit token issuance, verification, and the HTTP
// middleware that gates authenticated endpoints. M1 policy is intentionally
// minimal: tokens carry device + capability facts and an expiry check;
// verifier asserts current device + requested capability.
package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// LoadOrCreateKeypair loads the bae64-server biscuit root keypair from
// stateDir or generates and persists a new one on first run. Private key
// is mode 0600. Public key is mode 0644 so daemons can copy it during
// enrollment without permission contortions.
func LoadOrCreateKeypair(stateDir string) (pub ed25519.PublicKey, priv ed25519.PrivateKey, err error) {
	privPath := filepath.Join(stateDir, "server-private.key")
	pubPath := filepath.Join(stateDir, "server-public.key")

	privHex, err := os.ReadFile(privPath)
	if err == nil {
		privBytes, err := hex.DecodeString(string(privHex))
		if err != nil {
			return nil, nil, fmt.Errorf("decode private key: %w", err)
		}
		if len(privBytes) != ed25519.PrivateKeySize {
			return nil, nil, fmt.Errorf("private key wrong size: %d", len(privBytes))
		}
		priv = ed25519.PrivateKey(privBytes)
		pub = priv.Public().(ed25519.PublicKey)
		return pub, priv, nil
	}
	if !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("read private key: %w", err)
	}

	pub, priv, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate keypair: %w", err)
	}
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv)), 0o600); err != nil {
		return nil, nil, fmt.Errorf("write private key: %w", err)
	}
	if err := os.WriteFile(pubPath, []byte(hex.EncodeToString(pub)), 0o644); err != nil {
		return nil, nil, fmt.Errorf("write public key: %w", err)
	}
	return pub, priv, nil
}

// LoadPublicKey reads the server public key from disk. Daemons receive
// the key during enrollment and persist it under their state dir.
func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pub, err := hex.DecodeString(string(b))
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key wrong size: %d", len(pub))
	}
	return ed25519.PublicKey(pub), nil
}

func WritePublicKey(path string, pub ed25519.PublicKey) error {
	return os.WriteFile(path, []byte(hex.EncodeToString(pub)), 0o644)
}
