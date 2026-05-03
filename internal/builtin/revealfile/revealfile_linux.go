package revealfile

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
)

// Linux can't reliably select a file inside the file manager from the
// command line (xdg-open opens the path itself, no selection support).
// We open the containing directory and let the user spot the file.
func reveal(ctx context.Context, path string) error {
	dir := filepath.Dir(path)
	if err := exec.CommandContext(ctx, "xdg-open", dir).Run(); err != nil {
		return fmt.Errorf("xdg-open: %w", err)
	}
	return nil
}
