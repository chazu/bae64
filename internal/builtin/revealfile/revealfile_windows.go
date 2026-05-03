package revealfile

import (
	"context"
	"fmt"
	"os/exec"
)

func reveal(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, "explorer", "/select,"+path)
	if err := cmd.Run(); err != nil {
		// explorer.exe returns exit code 1 even on success in some Windows
		// versions; treat exit-status-1 as benign.
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil
		}
		return fmt.Errorf("explorer: %w", err)
	}
	return nil
}
