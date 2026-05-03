package notify

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// showNotification posts a notification via osascript. macOS will prompt
// the user to allow notifications from `osascript` on first run.
func showNotification(ctx context.Context, title, body string) error {
	script := fmt.Sprintf(`display notification "%s" with title "%s"`,
		osascriptEscape(body), osascriptEscape(title))
	if err := exec.CommandContext(ctx, "osascript", "-e", script).Run(); err != nil {
		return fmt.Errorf("osascript: %w", err)
	}
	return nil
}

// osascriptEscape escapes characters with special meaning inside an
// AppleScript double-quoted string literal.
func osascriptEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return r.Replace(s)
}
