package procs

import (
	"fmt"
	"strings"
	"syscall"
)

var allowedSignals = map[string]syscall.Signal{
	"TERM": syscall.SIGTERM, "KILL": syscall.SIGKILL, "HUP": syscall.SIGHUP,
	"INT": syscall.SIGINT, "QUIT": syscall.SIGQUIT, "USR1": syscall.SIGUSR1,
	"USR2": syscall.SIGUSR2, "CONT": syscall.SIGCONT, "STOP": syscall.SIGSTOP,
	"TSTP": syscall.SIGTSTP,
}

// Kill sends signal (e.g. "TERM", "KILL") to a pid.
func Kill(pid int, signal string) error {
	sig, ok := allowedSignals[strings.ToUpper(signal)]
	if !ok {
		return fmt.Errorf("unsupported signal %q", signal)
	}
	return syscall.Kill(pid, sig)
}
