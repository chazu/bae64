package openurl

import (
	"context"
	"fmt"
	"os/exec"
)

func openInBrowser(ctx context.Context, u string) error {
	cmd := exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", u)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rundll32: %w", err)
	}
	return nil
}
