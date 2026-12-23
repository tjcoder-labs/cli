//go:build !windows

package tui

import (
	"os/exec"
	"syscall"
	"time"
)

// ownProcessGroup makes cancelling cmd's context stop everything it started.
// The Termux commands are shell scripts: killing only the script leaves its
// child talking, or holding the microphone.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 500 * time.Millisecond
}
