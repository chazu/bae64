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
		{"a.b-c_d", "x.y_z"}, // every special char in one go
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
	if got := *tools[0].OfTool; got.Name != "desktop_H_1--bae64_D_open_url" {
		t.Fatalf("unexpected tool name: %s", got.Name)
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
	props := tools[0].OfTool.InputSchema.Properties
	if props == nil {
		t.Fatal("properties not preserved on tool input schema")
	}
	if got := tools[0].OfTool.InputSchema.Required; len(got) != 1 || got[0] != "url" {
		t.Fatalf("required not preserved: %v", got)
	}
}
