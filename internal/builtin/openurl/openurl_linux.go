package openurl

import (
	"context"
	"fmt"
	"os/exec"
)

func openInBrowser(ctx context.Context, u string) error {
	if err := exec.CommandContext(ctx, "xdg-open", u).Run(); err != nil {
		return fmt.Errorf("xdg-open: %w", err)
	}
	return nil
}
