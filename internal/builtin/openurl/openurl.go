// Package openurl implements the bae64.open_url capability.
package openurl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

const Name = "bae64.open_url"

type Args struct {
	URL string `json:"url"`
}

func Manifest() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        Name,
		Description: "Open a URL in the device's default browser.",
		Kind:        proto.KindCall,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"properties": {
				"url": {"type": "string", "format": "uri"}
			},
			"required": ["url"],
			"additionalProperties": false
		}`),
	}
}

func Handler(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var a Args
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if a.URL == "" {
		return nil, fmt.Errorf("url is required")
	}
	u, err := url.Parse(a.URL)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("only http(s) urls are allowed, got scheme %q", u.Scheme)
	}
	if err := openInBrowser(ctx, a.URL); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": true})
}

func Register(r *capability.Registry) error {
	return r.AddBuiltinCall(Manifest(), Handler)
}
