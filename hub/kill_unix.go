//go:build unix

package hub

import (
	"os/exec"
	"syscall"
)

// killGroup makes cancelling cmd also stop its children. uv starts Python as a
// separate process that would otherwise keep uploading.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
