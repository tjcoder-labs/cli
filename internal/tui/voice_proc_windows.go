package tui

import (
	"os/exec"
	"time"
)

// ownProcessGroup only bounds the wait on Windows, where the voice commands
// are single processes.
func ownProcessGroup(cmd *exec.Cmd) { cmd.WaitDelay = 500 * time.Millisecond }
