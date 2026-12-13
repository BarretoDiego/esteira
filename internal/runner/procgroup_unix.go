//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// isolateProcessGroup roda o comando em um grupo próprio e, ao cancelar,
// mata o grupo inteiro.
func isolateProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
