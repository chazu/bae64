package agent

import (
	"encoding/json"
	"testing"

	"github.com/chazu/bae64/proto"
)

func TestToolNameRoundtrip(t *testing.T) {
	cases := []struct {
		device, cap string
	}{
		{"desktop-1", "bae64.open_url"},
		{"laptop_2", "spotify.play_track"},
		{"my-mini", "shell.run"},
		{"a.b-c_d", "x.y_z"},
	}
	for _, c := range cases {
		name := ToolNameFor(c.device, c.cap)
		gotDev, gotCap, ok := ParseToolName(name)
		if !ok {
			t.Fatalf("parse failed for %s/%s -> %s", c.device, c.cap, name)
		}
		if gotDev != c.device {
			t.Errorf("device roundtrip: got %q want %q (encoded %q)", gotDev, c.device, name)
		}
		if gotCap != c.cap {
			t.Errorf("cap roundtrip: got %q want %q (encoded %q)", gotCap, c.cap, name)
		}
	}
}

func TestBuildTools_FiltersInfraCapabilities(t *testing.T) {
	fleet := []proto.DeviceCapabilities{{
		DeviceID: "desktop-1",
		Capabilities: []proto.CapabilityManifest{
			{Name: "bae64.open_url", Kind: proto.KindCall},
			{Name: "bae64.heartbeat", Kind: proto.KindCall},
			{Name: "bae64.presence", Kind: proto.KindCall},
			{Name: "bae64.events", Kind: proto.KindCall},
			{Name: "bae64.publish_capabilities", Kind: proto.KindCall},
		},
	}}
	tools, err := BuildTools(fleet, "")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool after filtering, got %d", len(tools))
	}
	if got := tools[0].Function.Name; got != "desktop_H_1--bae64_D_open_url" {
		t.Fatalf("unexpected tool name: %s", got)
	}
}

func TestBuildTools_SchemaPropertiesPreserved(t *testing.T) {
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {"url": {"type": "string"}},
		"required": ["url"]
	}`)
	fleet := []proto.DeviceCapabilities{{
		DeviceID: "d",
		Capabilities: []proto.CapabilityManifest{{
			Name: "bae64.open_url", Kind: proto.KindCall, ArgsSchema: schema,
		}},
	}}
	tools, err := BuildTools(fleet, "")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}
	params, ok := tools[0].Function.Parameters.(map[string]any)
	if !ok {
		t.Fatalf("parameters type: got %T, want map[string]any", tools[0].Function.Parameters)
	}
	props, ok := params["properties"].(map[string]any)
	if !ok || props["url"] == nil {
		t.Fatalf("properties not preserved: %v", params["properties"])
	}
	required, ok := params["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "url" {
		t.Fatalf("required not preserved: %v", params["required"])
	}
}
