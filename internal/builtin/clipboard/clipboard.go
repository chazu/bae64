// Package clipboard implements bae64.clipboard_set and bae64.clipboard_get.
// Linux targets the X11 CLIPBOARD selection only; PRIMARY is intentionally
// not exposed (different mental model, less useful in agent dispatch).
package clipboard

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

const (
	NameSet = "bae64.clipboard_set"
	NameGet = "bae64.clipboard_get"
)

type SetArgs struct {
	Text string `json:"text"`
}

func ManifestSet() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        NameSet,
		Description: "Replace the system clipboard contents with the given text.",
		Kind:        proto.KindCall,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"properties": {"text": {"type": "string"}},
			"required": ["text"],
			"additionalProperties": false
		}`),
	}
}

func ManifestGet() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        NameGet,
		Description: "Read the system clipboard's text contents.",
		Kind:        proto.KindCall,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"additionalProperties": false
		}`),
	}
}

func HandlerSet(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var a SetArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if err := setClipboard(ctx, a.Text); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true, "bytes": len(a.Text)})
}

func HandlerGet(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	text, err := getClipboard(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"text": text})
}

func Register(r *capability.Registry) error {
	if err := r.AddBuiltinCall(ManifestSet(), HandlerSet); err != nil {
		return err
	}
	return r.AddBuiltinCall(ManifestGet(), HandlerGet)
}
