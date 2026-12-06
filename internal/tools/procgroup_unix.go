//go:build !windows

package tools

import (
	"os/exec"
	"syscall"
)

// isolateProcessGroup puts cmd in its own process group so a timeout or
// cancel can kill the whole tree (bash plus anything it spawned), not
// just the shell. When detach is set the command also gets its own
// session (see detachFromTerminal), which implies a new group.
func isolateProcessGroup(cmd *exec.Cmd, detach bool) {
	if detach {
		detachFromTerminal(cmd, false)
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessTree SIGKILLs cmd's process group, falling back to the
// process itself. The caller still reaps the child with cmd.Wait.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}
