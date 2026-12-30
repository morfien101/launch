//go:build linux || darwin

package processmanager

import (
	"os"
	"os/exec"
	"syscall"
)

func prepareGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func signalGroup(cmd *exec.Cmd, s os.Signal) error {
	err := syscall.Kill(-cmd.Process.Pid, s.(syscall.Signal))
	if err == syscall.ESRCH {
		return os.ErrProcessDone
	}
	return err
}
