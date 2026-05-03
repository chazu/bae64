// Package screenshot implements bae64.capture_screenshot as a true
// download-kind capability — raw PNG bytes flow back over the HTTP
// response body, with `image/png` Content-Type.
package screenshot

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"

	"github.com/kbinani/screenshot"

	"github.com/chazu/bae64/internal/capability"
	"github.com/chazu/bae64/proto"
)

const Name = "bae64.capture_screenshot"

type Args struct {
	Display int `json:"display,omitempty"`
}

func Manifest() proto.CapabilityManifest {
	return proto.CapabilityManifest{
		Name:        Name,
		Description: "Capture a screenshot of the given display (default: primary). Returns PNG bytes.",
		Kind:        proto.KindDownload,
		ArgsSchema: json.RawMessage(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"properties": {
				"display": {"type": "integer", "minimum": 0, "default": 0}
			},
			"additionalProperties": false
		}`),
	}
}

func Handler(_ context.Context, raw json.RawMessage, w io.Writer) (string, error) {
	a := Args{Display: 0}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("decode args: %w", err)
		}
	}
	n := screenshot.NumActiveDisplays()
	if n == 0 {
		return "", fmt.Errorf("no active displays")
	}
	if a.Display >= n || a.Display < 0 {
		return "", fmt.Errorf("display %d out of range (have %d)", a.Display, n)
	}
	bounds := screenshot.GetDisplayBounds(a.Display)
	img, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return "", fmt.Errorf("capture: %w", err)
	}
	if err := png.Encode(w, img); err != nil {
		return "", fmt.Errorf("png encode: %w", err)
	}
	return "image/png", nil
}

func Register(r *capability.Registry) error {
	return r.AddBuiltinDownload(Manifest(), Handler)
}
