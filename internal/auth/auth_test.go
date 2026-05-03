package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func newTestKeypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("genkey: %v", err)
	}
	return pub, priv
}

func TestIssueAndAuthorize_HappyPath(t *testing.T) {
	pub, priv := newTestKeypair(t)
	iss := NewIssuer(priv)
	ver := NewVerifier(pub)

	tok, err := iss.IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url", "bae64.notify"}, time.Hour)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	if err := ver.Authorize(tok, "desktop-1", "bae64.open_url"); err != nil {
		t.Fatalf("authorize granted cap: %v", err)
	}
	if err := ver.Authorize(tok, "desktop-1", "bae64.notify"); err != nil {
		t.Fatalf("authorize second granted cap: %v", err)
	}
}

func TestAuthorize_WrongDevice(t *testing.T) {
	pub, priv := newTestKeypair(t)
	tok, _ := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, time.Hour)
	ver := NewVerifier(pub)

	if err := ver.Authorize(tok, "laptop-2", "bae64.open_url"); err == nil {
		t.Fatal("expected denial when token's device differs from requested device")
	}
}

func TestAuthorize_UngrantedCapability(t *testing.T) {
	pub, priv := newTestKeypair(t)
	tok, _ := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, time.Hour)
	ver := NewVerifier(pub)

	if err := ver.Authorize(tok, "desktop-1", "bae64.notify"); err == nil {
		t.Fatal("expected denial for capability not in token")
	}
}

func TestAuthorize_Expired(t *testing.T) {
	pub, priv := newTestKeypair(t)
	tok, _ := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, -time.Minute) // already expired
	ver := NewVerifier(pub)

	if err := ver.Authorize(tok, "desktop-1", "bae64.open_url"); err == nil {
		t.Fatal("expected denial for expired token")
	}
}

func TestAuthorize_WrongSigningKey(t *testing.T) {
	pubA, _ := newTestKeypair(t)
	_, privB := newTestKeypair(t)
	tok, _ := NewIssuer(privB).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, time.Hour)
	ver := NewVerifier(pubA)

	if err := ver.Authorize(tok, "desktop-1", "bae64.open_url"); err == nil {
		t.Fatal("expected signature failure when verifier uses different public key")
	}
}
