//go:build unix

package codexcli

import (
	"os/exec"
	"syscall"
)

// killGroup runs codex in its own process group and, when the context ends,
// kills the whole group, so nothing codex started is left running.
func killGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
