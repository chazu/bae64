package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func setClipboard(ctx context.Context, text string) error {
	cmd := exec.CommandContext(ctx, "clip")
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clip: %w", err)
	}
	return nil
}

func getClipboard(ctx context.Context) (string, error) {
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", "Get-Clipboard")
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("get-clipboard: %w", err)
	}
	// Get-Clipboard adds a trailing newline; trim to match macOS behavior.
	return strings.TrimRight(buf.String(), "\r\n"), nil
}
