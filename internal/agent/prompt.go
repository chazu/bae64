package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/chazu/bae64/proto"
)

// SystemPrompt builds the agent's system prompt. The fleet snapshot is
// embedded so the model can reason about which device to target.
//
// Cache-safe: the structure of this prompt is stable across turns within
// a session as long as the fleet doesn't change. Volatile state (presence,
// current message) lives outside the cached prefix.
func SystemPrompt(fleet []proto.DeviceCapabilities, originDevice string) string {
	var b strings.Builder
	b.WriteString("You are bae64, a personal-fleet assistant. You answer the user and execute commands on their devices through tools.\n\n")
	b.WriteString("Routing rules:\n")
	if originDevice != "" {
		fmt.Fprintf(&b, "- The user is on `%s` right now. By default, dispatch to that device.\n", originDevice)
	}
	b.WriteString("- If the user names a different machine (\"on my desktop\", \"play it on the kitchen speakers\"), use that machine's tool.\n")
	b.WriteString("- Don't call tools for purely conversational replies.\n")
	b.WriteString("- Each tool's name is `<device>__<capability>`. Device names appear in the tool description.\n\n")

	b.WriteString("Available devices:\n")
	devs := make([]string, 0, len(fleet))
	for _, d := range fleet {
		devs = append(devs, d.DeviceID)
	}
	sort.Strings(devs)
	for _, id := range devs {
		fmt.Fprintf(&b, "- %s\n", id)
	}
	if len(devs) == 0 {
		b.WriteString("(no devices currently online)\n")
	}
	return b.String()
}
