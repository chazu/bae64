package openurl

import (
	"context"
	"fmt"
	"os/exec"
)

func openInBrowser(ctx context.Context, u string) error {
	if err := exec.CommandContext(ctx, "open", u).Run(); err != nil {
		return fmt.Errorf("open: %w", err)
	}
	return nil
}
