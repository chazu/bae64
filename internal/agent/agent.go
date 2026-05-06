package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	openai "github.com/sashabaranov/go-openai"

	"github.com/chazu/bae64/proto"
)

// MaxTurns caps how many tool-use rounds the agent will run before giving
// up. Each turn = one model call + tool dispatches.
const MaxTurns = 8

// DefaultModel is used when BAE64_AGENT_MODEL is unset. Routes via
// OpenRouter's Anthropic-compatible model alias by default.
const DefaultModel = "anthropic/claude-sonnet-4.5"

// Dispatcher is how the agent issues commands. The production
// implementation forwards to bae64-server's /dispatch path; tests can swap
// in a fake.
type Dispatcher interface {
	Dispatch(ctx context.Context, env proto.Envelope) (proto.Result, error)
}

// FleetView is what the agent reads from the server's state at request
// time.
type FleetView interface {
	Capabilities() []proto.DeviceCapabilities
	OnlineDevices() []string
}

// OutboundChunk is one event in the agent's outbound stream to the chat
// client. Type discriminates the variant.
type OutboundChunk struct {
	Type       string          `json:"type"` // "text" | "tool_use" | "tool_result" | "done" | "error"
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
	Client     *openai.Client
	Model      string
	Dispatcher Dispatcher
	Fleet      FleetView
	Logger     *slog.Logger
	MaxTokens  int
}

// NewAgent constructs an Agent. baseURL and model may be empty; baseURL
// empty means the SDK's default (OpenAI). Pass an OpenRouter URL to route
// requests through OpenRouter (any model in their catalog works).
func NewAgent(apiKey, baseURL, model string, dispatcher Dispatcher, fleet FleetView, logger *slog.Logger) *Agent {
	cfg := openai.DefaultConfig(apiKey)
	if baseURL != "" {
		cfg.BaseURL = baseURL
	}
	if model == "" {
		model = DefaultModel
	}
	return &Agent{
		Client:     openai.NewClientWithConfig(cfg),
		Model:      model,
		Dispatcher: dispatcher,
		Fleet:      fleet,
		Logger:     logger,
		MaxTokens:  4096,
	}
}

// Run executes the agent loop and pushes chunks to `out`. Returns when
// the model emits stop, MaxTurns is hit, or ctx is cancelled.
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

	messages := []openai.ChatCompletionMessage{
		{Role: openai.ChatMessageRoleSystem, Content: SystemPrompt(fleet, in.OriginDevice)},
		{Role: openai.ChatMessageRoleUser, Content: in.Message},
	}

	for turn := 0; turn < MaxTurns; turn++ {
		req := openai.ChatCompletionRequest{
			Model:     a.Model,
			Messages:  messages,
			MaxTokens: a.MaxTokens,
			Tools:     tools,
		}
		resp, err := a.Client.CreateChatCompletion(ctx, req)
		if err != nil {
			a.emit(ctx, out, OutboundChunk{Type: "error", Error: err.Error()})
			return err
		}
		if len(resp.Choices) == 0 {
			err := errors.New("no choices in response")
			a.emit(ctx, out, OutboundChunk{Type: "error", Error: err.Error()})
			return err
		}

		choice := resp.Choices[0]
		msg := choice.Message

		if msg.Content != "" {
			a.emit(ctx, out, OutboundChunk{Type: "text", Text: msg.Content})
		}
		for _, tc := range msg.ToolCalls {
			a.emit(ctx, out, OutboundChunk{
				Type:      "tool_use",
				ToolName:  tc.Function.Name,
				ToolInput: json.RawMessage(tc.Function.Arguments),
			})
		}

		// Append the assistant message verbatim so subsequent tool messages
		// can reference its tool_call_ids.
		messages = append(messages, msg)

		if choice.FinishReason != openai.FinishReasonToolCalls || len(msg.ToolCalls) == 0 {
			return nil
		}

		for _, tc := range msg.ToolCalls {
			body, isErr := a.runTool(ctx, in.OriginDevice, tc)
			a.emit(ctx, out, OutboundChunk{
				Type:       "tool_result",
				ToolName:   tc.Function.Name,
				ToolResult: json.RawMessage(body),
				Error:      errStringIf(isErr, body),
			})
			messages = append(messages, openai.ChatCompletionMessage{
				Role:       openai.ChatMessageRoleTool,
				ToolCallID: tc.ID,
				Content:    body,
			})
		}
	}
	a.emit(ctx, out, OutboundChunk{Type: "error", Error: "max turns exceeded"})
	return errors.New("max turns exceeded")
}

func (a *Agent) runTool(ctx context.Context, origin string, tc openai.ToolCall) (body string, isErr bool) {
	deviceID, capName, ok := ParseToolName(tc.Function.Name)
	if !ok {
		return "tool name does not match <device>--<cap>", true
	}
	env := proto.Envelope{
		OriginDevice: origin,
		TargetDevice: deviceID,
		Capability:   capName,
		Args:         json.RawMessage(tc.Function.Arguments),
	}
	res, err := a.Dispatcher.Dispatch(ctx, env)
	switch {
	case err != nil:
		return "dispatch error: " + err.Error(), true
	case !res.OK:
		return "capability error: " + res.Error, true
	default:
		return string(res.Value), false
	}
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
