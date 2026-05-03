package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/chazu/bae64/proto"
)

// MaxTurns caps how many tool-use rounds the agent will run before giving
// up. Each turn = one model call + tool dispatches.
const MaxTurns = 8

// Dispatcher is how the agent issues commands. The production
// implementation forwards to bae64-server's /dispatch path; tests can swap
// in a fake.
type Dispatcher interface {
	Dispatch(ctx context.Context, env proto.Envelope) (proto.Result, error)
}

// FleetView is what the agent reads from the server's state at request
// time. Decoupled from the concrete server types so the agent stays
// testable.
type FleetView interface {
	Capabilities() []proto.DeviceCapabilities
	OnlineDevices() []string
}

// OutboundChunk is one event in the agent's outbound stream to the chat
// client. Type discriminates the variant.
type OutboundChunk struct {
	Type       string          `json:"type"`                  // "text" | "tool_use" | "tool_result" | "done" | "error"
	Text       string          `json:"text,omitempty"`
	ToolName   string          `json:"tool_name,omitempty"`
	ToolInput  json.RawMessage `json:"tool_input,omitempty"`
	ToolResult json.RawMessage `json:"tool_result,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// Inbound is one user message handed to the agent.
type Inbound struct {
	Message      string
	OriginDevice string
}

type Agent struct {
	Client     anthropic.Client
	Model      anthropic.Model
	Dispatcher Dispatcher
	Fleet      FleetView
	Logger     *slog.Logger
	MaxTokens  int64
}

// NewAgent constructs an Agent with sensible defaults.
func NewAgent(apiKey string, dispatcher Dispatcher, fleet FleetView, logger *slog.Logger) *Agent {
	return &Agent{
		Client:     anthropic.NewClient(option.WithAPIKey(apiKey)),
		Model:      anthropic.ModelClaudeSonnet4_5,
		Dispatcher: dispatcher,
		Fleet:      fleet,
		Logger:     logger,
		MaxTokens:  4096,
	}
}

// Run executes the agent loop and pushes chunks to `out`. Returns when
// the model emits end_turn, MaxTurns is hit, or ctx is cancelled.
func (a *Agent) Run(ctx context.Context, in Inbound, out chan<- OutboundChunk) error {
	defer func() {
		select {
		case out <- OutboundChunk{Type: "done"}:
		case <-ctx.Done():
		}
	}()

	fleet := a.Fleet.Capabilities()
	tools, err := BuildTools(fleet, "")
	if err != nil {
		return fmt.Errorf("build tools: %w", err)
	}

	messages := []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(in.Message)),
	}
	systemBlocks := []anthropic.TextBlockParam{
		{
			Text: SystemPrompt(fleet, in.OriginDevice),
			// Cache the system prompt so subsequent turns within the
			// session reuse the prefix. Tools array is the other stable
			// portion, but caching tool definitions requires a separate
			// breakpoint that the SDK currently doesn't surface as cleanly.
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		},
	}

	for turn := 0; turn < MaxTurns; turn++ {
		params := anthropic.MessageNewParams{
			Model:     a.Model,
			MaxTokens: a.MaxTokens,
			Messages:  messages,
			System:    systemBlocks,
			Tools:     tools,
		}
		msg, err := a.Client.Messages.New(ctx, params)
		if err != nil {
			a.emit(ctx, out, OutboundChunk{Type: "error", Error: err.Error()})
			return err
		}

		// Append the assistant message to the running transcript so the next
		// turn's tool_use IDs resolve when we send tool_result blocks.
		assistantBlocks := make([]anthropic.ContentBlockParamUnion, 0, len(msg.Content))
		var toolUses []anthropic.ToolUseBlock

		for _, block := range msg.Content {
			switch v := block.AsAny().(type) {
			case anthropic.TextBlock:
				if v.Text != "" {
					a.emit(ctx, out, OutboundChunk{Type: "text", Text: v.Text})
				}
				assistantBlocks = append(assistantBlocks, anthropic.NewTextBlock(v.Text))
			case anthropic.ToolUseBlock:
				inputJSON, _ := json.Marshal(v.Input)
				a.emit(ctx, out, OutboundChunk{
					Type: "tool_use", ToolName: v.Name, ToolInput: inputJSON,
				})
				assistantBlocks = append(assistantBlocks, anthropic.NewToolUseBlock(v.ID, v.Input, v.Name))
				toolUses = append(toolUses, v)
			}
		}
		messages = append(messages, anthropic.NewAssistantMessage(assistantBlocks...))

		if msg.StopReason != anthropic.StopReasonToolUse || len(toolUses) == 0 {
			return nil
		}

		// Dispatch each tool call; collect tool_result blocks for the next turn.
		toolResults := make([]anthropic.ContentBlockParamUnion, 0, len(toolUses))
		for _, tu := range toolUses {
			deviceID, capName, ok := ParseToolName(tu.Name)
			if !ok {
				toolResults = append(toolResults,
					anthropic.NewToolResultBlock(tu.ID, "tool name does not match <device>--<cap>", true))
				continue
			}
			args, _ := json.Marshal(tu.Input)
			env := proto.Envelope{
				OriginDevice: in.OriginDevice,
				TargetDevice: deviceID,
				Capability:   capName,
				Args:         args,
			}
			res, derr := a.Dispatcher.Dispatch(ctx, env)
			var (
				body  string
				isErr bool
			)
			if derr != nil {
				body = "dispatch error: " + derr.Error()
				isErr = true
			} else if !res.OK {
				body = "capability error: " + res.Error
				isErr = true
			} else {
				body = string(res.Value)
			}
			a.emit(ctx, out, OutboundChunk{
				Type: "tool_result", ToolName: tu.Name, ToolResult: json.RawMessage(body),
				Error: errStringIf(isErr, body),
			})
			toolResults = append(toolResults, anthropic.NewToolResultBlock(tu.ID, body, isErr))
		}
		messages = append(messages, anthropic.NewUserMessage(toolResults...))
	}
	a.emit(ctx, out, OutboundChunk{Type: "error", Error: "max turns exceeded"})
	return errors.New("max turns exceeded")
}

func (a *Agent) emit(ctx context.Context, out chan<- OutboundChunk, c OutboundChunk) {
	select {
	case out <- c:
	case <-ctx.Done():
	}
}

func errStringIf(cond bool, s string) string {
	if cond {
		return s
	}
	return ""
}

