// Package channel defines the contract for a "channel adapter" — a
// component that bridges some external surface (CLI, Telegram, Slack,
// future web UI) to the agent's input/output.
//
// In M3, only the CLI is implemented, and it does so by going through the
// /chat HTTP endpoint rather than a programmatic Adapter — the endpoint
// IS the adapter for HTTP-shaped clients. This package exists so that
// when in-process adapters land (e.g., a Telegram bot that long-polls and
// must own its own message lifecycle), they have a stable interface to
// implement.
package channel

import (
	"context"

	"github.com/chazu/bae64/internal/agent"
)

// InboundMessage is what the adapter sends to the agent.
type InboundMessage struct {
	// Channel identifies the adapter ("cli", "telegram", ...).
	Channel string

	// ChannelUser is the channel-native identifier of the speaker.
	// CLI: tailnet identity. Telegram: chat id. Etc.
	ChannelUser string

	// OriginDevice, when set, gives the agent a default routing target
	// for command dispatch ("respond on the device the user typed
	// from"). Empty for non-device channels.
	OriginDevice string

	// OriginHint is free-form context the channel wants to inject into
	// the agent's view (current chat thread, location, etc.). Treated
	// as opaque by the agent runtime.
	OriginHint string

	// Message is the user's text.
	Message string
}

// Adapter receives user input and returns agent output as a stream.
type Adapter interface {
	Name() string
	Inbound() <-chan InboundMessage
	SendOutbound(ctx context.Context, channelUser string, chunks <-chan agent.OutboundChunk) error
}
