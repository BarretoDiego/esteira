//go:build !unix

package runner

import "os/exec"

// isolateProcessGroup mata apenas o processo filho fora de Unix.
func isolateProcessGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Kill() }
}
