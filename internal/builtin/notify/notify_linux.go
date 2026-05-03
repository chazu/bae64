package notify

import (
	"context"
	"fmt"
	"os/exec"
)

// showNotification uses libnotify's `notify-send`. The binary must be
// installed on the host; document this in the README.
func showNotification(ctx context.Context, title, body string) error {
	if err := exec.CommandContext(ctx, "notify-send", title, body).Run(); err != nil {
		return fmt.Errorf("notify-send: %w", err)
	}
	return nil
}
