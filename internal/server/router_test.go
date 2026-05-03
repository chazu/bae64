package server

import (
	"testing"
	"time"

	"github.com/chazu/bae64/proto"
)

func TestPickTarget_ExplicitTargetWins(t *testing.T) {
	v := NewPresenceView()
	v.Update(proto.PresenceUpdate{DeviceID: "laptop", Active: true, Timestamp: time.Now()})

	got := PickTarget(proto.Envelope{
		TargetDevice: "desktop",
		OriginDevice: "phone",
	}, v)
	if got != "desktop" {
		t.Fatalf("want desktop, got %q", got)
	}
}

func TestPickTarget_FallsBackToOrigin(t *testing.T) {
	v := NewPresenceView()
	v.Update(proto.PresenceUpdate{DeviceID: "laptop", Active: true, Timestamp: time.Now()})

	got := PickTarget(proto.Envelope{OriginDevice: "phone"}, v)
	if got != "phone" {
		t.Fatalf("want phone, got %q", got)
	}
}

func TestPickTarget_FallsBackToMostRecentlyActive(t *testing.T) {
	v := NewPresenceView()
	v.Update(proto.PresenceUpdate{DeviceID: "older", Active: true, Timestamp: time.Now().Add(-time.Hour)})
	v.Update(proto.PresenceUpdate{DeviceID: "newer", Active: true, Timestamp: time.Now()})

	got := PickTarget(proto.Envelope{}, v)
	if got != "newer" {
		t.Fatalf("want newer (most recent), got %q", got)
	}
}

func TestPickTarget_NoActiveReturnsEmpty(t *testing.T) {
	v := NewPresenceView()
	v.Update(proto.PresenceUpdate{DeviceID: "laptop", Active: false, Timestamp: time.Now()})

	got := PickTarget(proto.Envelope{}, v)
	if got != "" {
		t.Fatalf("want empty when no active device, got %q", got)
	}
}
