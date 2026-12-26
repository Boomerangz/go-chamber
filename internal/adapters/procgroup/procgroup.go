// Package procgroup sends signals to child process groups safely.
package procgroup

import (
	"os"
	"syscall"
)

// Kill sends sig to the process group led by p when p is valid and not PID 0 or 1.
func Kill(p *os.Process, sig syscall.Signal) error {
	if p == nil {
		return nil
	}
	return KillPID(p.Pid, sig)
}

// KillPID sends sig to the process group led by pid when pid > 1.
// Guarding against pid <= 1 prevents signalling the caller's own group (0) or init (-1).
func KillPID(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return nil
	}
	return syscall.Kill(-pid, sig)
}
