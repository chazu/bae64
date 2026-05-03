package presence

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type darwinSource struct{}

func New() Source { return darwinSource{} }

// IdleSeconds reads HIDIdleTime from `ioreg`. The value is in nanoseconds.
// Sub-second precision isn't useful here so we floor to whole seconds.
func (darwinSource) IdleSeconds() (int, error) {
	out, err := exec.Command("ioreg", "-c", "IOHIDSystem").Output()
	if err != nil {
		return 0, fmt.Errorf("ioreg: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		// Looking for: "HIDIdleTime" = 1234567890
		idx := strings.Index(line, `"HIDIdleTime"`)
		if idx < 0 {
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			continue
		}
		ns, err := strconv.ParseInt(strings.TrimSpace(line[eq+1:]), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse HIDIdleTime: %w", err)
		}
		return int(ns / 1_000_000_000), nil
	}
	return 0, fmt.Errorf("HIDIdleTime not found in ioreg output")
}
