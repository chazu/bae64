// Package agent runs the OpenAI-compatible loop that translates user
// messages into capability dispatches across the fleet. The provider can
// be Anthropic, OpenAI, OpenRouter, or any service that speaks the OpenAI
// chat-completions protocol.
package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	openai "github.com/sashabaranov/go-openai"

	"github.com/chazu/bae64/proto"
)

// OpenAI tool/function names match `^[a-zA-Z0-9_-]{1,64}$`, so we encode
// `.` and `-` reversibly in each half of the (device, capability) pair.
//
//	`.`  → `_D_`
//	`-`  → `_H_`
//
// The two halves are joined by `--`, which can't appear in encoded output
// because `-` itself is encoded as `_H_`.
const toolNameSeparator = "--"

func encodeNameSegment(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r == '.':
			b.WriteString("_D_")
		case r == '-':
			b.WriteString("_H_")
		}
	}
	return b.String()
}

func decodeNameSegment(s string) string {
	s = strings.ReplaceAll(s, "_D_", ".")
	s = strings.ReplaceAll(s, "_H_", "-")
	return s
}

func ToolNameFor(deviceID, capabilityName string) string {
	return encodeNameSegment(deviceID) + toolNameSeparator + encodeNameSegment(capabilityName)
}

func ParseToolName(name string) (deviceID, capabilityName string, ok bool) {
	parts := strings.SplitN(name, toolNameSeparator, 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return decodeNameSegment(parts[0]), decodeNameSegment(parts[1]), true
}

// BuildTools converts the fleet's capability map into OpenAI tool params.
// `restrictDevice` (optional) filters to a single device — useful when an
// app wants the agent to only act on its own machine.
func BuildTools(fleet []proto.DeviceCapabilities, restrictDevice string) ([]openai.Tool, error) {
	tools := make([]openai.Tool, 0, 32)
	for _, dev := range fleet {
		if restrictDevice != "" && dev.DeviceID != restrictDevice {
			continue
		}
		for _, m := range dev.Capabilities {
			if isInfraCapability(m.Name) {
				continue
			}
			params, err := paramsFromManifest(m)
			if err != nil {
				return nil, fmt.Errorf("schema for %s/%s: %w", dev.DeviceID, m.Name, err)
			}
			tools = append(tools, openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        ToolNameFor(dev.DeviceID, m.Name),
					Description: fmt.Sprintf("[device: %s] %s", dev.DeviceID, m.Description),
					Parameters:  params,
				},
			})
		}
	}
	return tools, nil
}

func isInfraCapability(name string) bool {
	switch name {
	case "bae64.heartbeat", "bae64.presence", "bae64.events", "bae64.publish_capabilities":
		return true
	}
	return false
}

// paramsFromManifest hands the manifest's args_schema (JSON Schema) to the
// OpenAI tool's Parameters field. OpenAI accepts the full JSON Schema
// document; if the manifest is empty we fall back to an empty object schema
// so providers don't reject the tool definition.
func paramsFromManifest(m proto.CapabilityManifest) (any, error) {
	if len(m.ArgsSchema) == 0 {
		return map[string]any{"type": "object", "properties": map[string]any{}}, nil
	}
	var v any
	if err := json.Unmarshal(m.ArgsSchema, &v); err != nil {
		return nil, err
	}
	return v, nil
}
