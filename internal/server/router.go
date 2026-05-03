package server

import (
	"github.com/chazu/bae64/proto"
)

// PickTarget resolves the device an envelope should be dispatched to,
// consulting presence only when neither target nor origin is set.
//
//	target_device set            → use it
//	target_device empty + origin → use origin
//	both empty                   → most recently active device, if any
func PickTarget(env proto.Envelope, view *PresenceView) string {
	if env.TargetDevice != "" {
		return env.TargetDevice
	}
	if env.OriginDevice != "" {
		return env.OriginDevice
	}
	return view.MostRecentlyActive()
}
