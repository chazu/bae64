// Package revealfile implements bae64.reveal_file — show a path in the
// platform's file manager, ideally with the file selected.
package revealfile

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

const Name = "bae64.reveal_file"

type Args struct {
	Path string `json:"path"`
}

func Manifest() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        Name,
		Description: "Open the device's file manager focused on the given path. On macOS and Windows the file is selected; on Linux the containing directory is opened.",
		Kind:        proto.KindCall,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"properties": {"path": {"type": "string", "minLength": 1}},
			"required": ["path"],
			"additionalProperties": false
		}`),
	}
}

func Handler(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var a Args
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if a.Path == "" {
		return nil, fmt.Errorf("path is required")
	}
	abs, err := filepath.Abs(a.Path)
	if err != nil {
		return nil, fmt.Errorf("absolute path: %w", err)
	}
	if err := reveal(ctx, abs); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true, "path": abs})
}

func Register(r *capability.Registry) error {
	return r.AddBuiltinCall(Manifest(), Handler)
}
