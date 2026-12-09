package agent

import "github.com/blackdragon/blackdragon/internal/toolguard"

// The host-mode Bash guard must not engage while a sandbox is active: the
// container already enforces memory/PID/timeout limits, and a second limit
// kills commands at the wrong threshold. SandboxRequired is the same probe the
// sandbox wrapper uses, so the two can never disagree.
func init() {
	toolguard.SandboxActive = SandboxRequired
}
