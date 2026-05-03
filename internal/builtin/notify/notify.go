// Package notify implements the bae64.notify capability — a simple OS-level
// toast/notification with a title and body.
package notify

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

const Name = "bae64.notify"

type Args struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func Manifest() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        Name,
		Description: "Show an OS notification with a title and body.",
		Kind:        proto.KindCall,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"properties": {
				"title": {"type": "string", "minLength": 1},
				"body":  {"type": "string"}
			},
			"required": ["title"],
			"additionalProperties": false
		}`),
	}
}

func Handler(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var a Args
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if a.Title == "" {
		return nil, fmt.Errorf("title is required")
	}
	if err := showNotification(ctx, a.Title, a.Body); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true})
}

func Register(r *capability.Registry) error {
	return r.AddBuiltinCall(Manifest(), Handler)
}
