//go:build windows

package agent

import (
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup  = 0x00000200
	detachedProcess        = 0x00000008
	createBreakawayFromJob = 0x01000000
)

// startDetached starts exe with no console (DETACHED_PROCESS) in its own
// process group, with stdio on NUL. It first asks to break away from the
// hook's job object, so it survives Claude Code ending the hook's job; if the
// job forbids breakaway that fails, and it retries without.
func startDetached(exe string, args ...string) error {
	flags := []uint32{
		detachedProcess | createNewProcessGroup | createBreakawayFromJob,
		detachedProcess | createNewProcessGroup,
	}
	var err error
	for _, f := range flags {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: f, HideWindow: true}
		if err = cmd.Start(); err == nil {
			return cmd.Process.Release()
		}
	}
	return err
}
