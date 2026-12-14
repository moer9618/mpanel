package proj

import (
	"os/exec"
	"syscall"
)

// setpgid makes the child a process-group leader so we can kill the
// whole tree (e.g. `npm start` spawning node).
func setpgid(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProc(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	// negative pid kills the whole process group
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
