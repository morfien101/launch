//go:build !linux && !darwin

package processmanager

import (
	"os"
	"os/exec"
)

func prepareGroup(cmd *exec.Cmd)                   {}
func signalGroup(cmd *exec.Cmd, s os.Signal) error { return cmd.Process.Signal(s) }
