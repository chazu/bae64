// Package agent runs the Anthropic-backed loop that translates user
// messages into capability dispatches across the fleet.
package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"

	"github.com/chazu/bae64/proto"
)

// Anthropic tool names match `^[a-zA-Z0-9_-]{1,64}$`, so we need a
// reversible encoding for `.` (common in capability namespaces) and any
// other character that doesn't fit.
//
// Encoding rules (applied to each half independently):
//
//	`.`  → `_D_`
//	`-`  → `_H_`
//
// Underscores pass through untouched; capability names like
// `bae64.open_url` round-trip cleanly to `bae64_D_open_url` and back.
//
// The two halves are joined by `--`, which can't appear in encoded output
// since `-` itself is encoded as `_H_`.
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
		default:
			// Unrepresentable; drop. Real device IDs and capability names
			// don't carry weird characters in practice.
		}
	}
	return b.String()
}

func decodeNameSegment(s string) string {
	s = strings.ReplaceAll(s, "_D_", ".")
	s = strings.ReplaceAll(s, "_H_", "-")
	return s
}

// ToolNameFor renders the agent-visible tool name for a (device, capability).
func ToolNameFor(deviceID, capabilityName string) string {
	return encodeNameSegment(deviceID) + toolNameSeparator + encodeNameSegment(capabilityName)
}

// ParseToolName splits and decodes an agent tool-call name back into
// (device, capability). Returns ok=false if the name doesn't conform.
func ParseToolName(name string) (deviceID, capabilityName string, ok bool) {
	parts := strings.SplitN(name, toolNameSeparator, 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return decodeNameSegment(parts[0]), decodeNameSegment(parts[1]), true
}

// BuildTools converts the fleet's capability map into Anthropic tool params.
// `restrictDevice` (optional) filters to a single device — useful when an
// app wants the agent to only act on its own machine.
func BuildTools(fleet []proto.DeviceCapabilities, restrictDevice string) ([]anthropic.ToolUnionParam, error) {
	tools := make([]anthropic.ToolUnionParam, 0, 32)
	for _, dev := range fleet {
		if restrictDevice != "" && dev.DeviceID != restrictDevice {
			continue
		}
		for _, m := range dev.Capabilities {
			// Skip infra-only capabilities — the agent should never call these.
			if isInfraCapability(m.Name) {
				continue
			}
			schema, err := schemaFromManifest(m)
			if err != nil {
				return nil, fmt.Errorf("schema for %s/%s: %w", dev.DeviceID, m.Name, err)
			}
			t := anthropic.ToolParam{
				Name:        ToolNameFor(dev.DeviceID, m.Name),
				Description: param.NewOpt(fmt.Sprintf("[device: %s] %s", dev.DeviceID, m.Description)),
				InputSchema: schema,
			}
			tools = append(tools, anthropic.ToolUnionParam{OfTool: &t})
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

// schemaFromManifest converts a manifest's args_schema (JSON Schema) into
// Anthropic's ToolInputSchemaParam by extracting `properties` and `required`.
func schemaFromManifest(m proto.CapabilityManifest) (anthropic.ToolInputSchemaParam, error) {
	if len(m.ArgsSchema) == 0 {
		return anthropic.ToolInputSchemaParam{}, nil
	}
	var s struct {
		Properties any      `json:"properties"`
		Required   []string `json:"required"`
	}
	if err := json.Unmarshal(m.ArgsSchema, &s); err != nil {
		return anthropic.ToolInputSchemaParam{}, err
	}
	return anthropic.ToolInputSchemaParam{
		Properties: s.Properties,
		Required:   s.Required,
	}, nil
}
