package auth

import (
	"testing"
	"time"
)

func TestAttenuate_NarrowsCapabilities(t *testing.T) {
	pub, priv := newTestKeypair(t)
	tok, err := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url", "bae64.notify"}, time.Hour)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	attn, err := Attenuate(tok, []string{"bae64.open_url"}, 0)
	if err != nil {
		t.Fatalf("attenuate: %v", err)
	}

	ver := NewVerifier(pub)
	if err := ver.Authorize(attn, "desktop-1", "bae64.open_url"); err != nil {
		t.Fatalf("authorize allowed cap: %v", err)
	}
	if err := ver.Authorize(attn, "desktop-1", "bae64.notify"); err == nil {
		t.Fatal("attenuated token should not grant bae64.notify")
	}
}

func TestAttenuate_CannotWiden(t *testing.T) {
	pub, priv := newTestKeypair(t)
	// Original token only grants open_url.
	tok, err := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, time.Hour)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	// Attempt to "widen" by allowing notify in the attenuation block.
	// Because the original token doesn't carry capability("bae64.notify"),
	// authorization should still fail.
	attn, err := Attenuate(tok, []string{"bae64.open_url", "bae64.notify"}, 0)
	if err != nil {
		t.Fatalf("attenuate: %v", err)
	}

	ver := NewVerifier(pub)
	if err := ver.Authorize(attn, "desktop-1", "bae64.notify"); err == nil {
		t.Fatal("attenuation must not be able to widen capabilities")
	}
}

func TestAttenuate_ShortenedExpiry(t *testing.T) {
	pub, priv := newTestKeypair(t)
	tok, _ := NewIssuer(priv).IssueDeviceToken("desktop-1",
		[]string{"bae64.open_url"}, time.Hour)

	attn, err := Attenuate(tok, []string{"bae64.open_url"}, -time.Minute)
	if err != nil {
		t.Fatalf("attenuate: %v", err)
	}
	ver := NewVerifier(pub)
	if err := ver.Authorize(attn, "desktop-1", "bae64.open_url"); err == nil {
		t.Fatal("attenuated token with past expiry should be rejected")
	}
}
