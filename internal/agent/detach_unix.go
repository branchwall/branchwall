//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// startDetached starts exe in a new session (setsid) with stdin, stdout and
// stderr on the null device. The child keeps running after the hook exits,
// is not in Claude Code's process group, and holds none of the hook's pipes,
// so Claude Code sees the hook finish at once.
func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
