//go:build windows

package tools

import "os/exec"

// isolateProcessGroup is a no-op on Windows.
func isolateProcessGroup(*exec.Cmd, bool) {}

// killProcessTree kills the process; Windows has no process groups here.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
