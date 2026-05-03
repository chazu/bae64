package notify

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// showNotification posts a Windows toast via PowerShell + BurntToast.
// The BurntToast module must be installed; document this in the README:
//
//	Install-Module -Name BurntToast -Scope CurrentUser -Force
func showNotification(ctx context.Context, title, body string) error {
	script := fmt.Sprintf(
		`Import-Module BurntToast; New-BurntToastNotification -Text "%s","%s"`,
		psEscape(title), psEscape(body),
	)
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", script)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("burnttoast: %w", err)
	}
	return nil
}

func psEscape(s string) string {
	r := strings.NewReplacer("`", "``", `"`, "`\"")
	return r.Replace(s)
}
