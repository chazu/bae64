package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// setClipboard uses xclip (preferred) or xsel as fallback. Document one
// of these as a host requirement in the README.
func setClipboard(ctx context.Context, text string) error {
	cmd, err := xclipOrXsel(ctx, true)
	if err != nil {
		return err
	}
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard set: %w", err)
	}
	return nil
}

func getClipboard(ctx context.Context) (string, error) {
	cmd, err := xclipOrXsel(ctx, false)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("clipboard get: %w", err)
	}
	return buf.String(), nil
}

func xclipOrXsel(ctx context.Context, in bool) (*exec.Cmd, error) {
	if path, err := exec.LookPath("xclip"); err == nil {
		if in {
			return exec.CommandContext(ctx, path, "-selection", "clipboard"), nil
		}
		return exec.CommandContext(ctx, path, "-selection", "clipboard", "-o"), nil
	}
	if path, err := exec.LookPath("xsel"); err == nil {
		if in {
			return exec.CommandContext(ctx, path, "--clipboard", "--input"), nil
		}
		return exec.CommandContext(ctx, path, "--clipboard", "--output"), nil
	}
	return nil, fmt.Errorf("neither xclip nor xsel found on PATH")
}
