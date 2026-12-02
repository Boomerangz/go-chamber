package pty

import (
	"os/exec"
	"sync"
	"syscall"
	"testing"
)

// recordSignals stands in for kill(2): these tests must never signal a
// real process they do not own.
func recordSignals(sh *shell) func() []int {
	var mu sync.Mutex
	var got []int
	sh.signal = func(pid int, _ syscall.Signal) error {
		mu.Lock()
		got = append(got, pid)
		mu.Unlock()
		return nil
	}
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		return append([]int(nil), got...)
	}
}

// Once the shell is reaped its pid, and with it the session id, may belong
// to someone else: a Close that comes after must signal nothing, even
// before Wait has said the shell exited.
func TestHangupAfterTheShellIsReapedSignalsNothing(t *testing.T) {
	sh, err := startShell(exec.Command("/bin/sh", "-c", "exit 0"), 80, 24, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	signals := recordSignals(sh)
	listed := false
	sh.members = func(int) ([]int, error) { listed = true; return nil, nil }
	_ = sh.cmd.Wait() // reaped, but exited is not closed yet
	if sh.hasExited() {
		t.Fatal("test needs the window between reaping and exited")
	}
	_ = sh.Close()
	if got := signals(); len(got) != 0 || listed {
		t.Fatalf("signalled %v (members listed: %v) after the shell was reaped", got, listed)
	}
}

// pid 0, 1 and negative pids reach a process group, init or everything:
// a member list must never pass them to kill.
func TestHangupNeverSignalsSpecialPids(t *testing.T) {
	sh, err := startShell(exec.Command("/bin/sh", "-c", "sleep 30"), 80, 24, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sh.cmd.Process.Kill(); _ = sh.cmd.Wait() }()
	signals := recordSignals(sh)
	sh.members = func(int) ([]int, error) { return []int{-1, 0, 1}, nil }
	sh.sameSession = func(int, int) bool { return true }
	sh.hangup()
	for _, pid := range signals() {
		if pid <= 1 {
			t.Fatalf("signalled pid %d", pid)
		}
	}
}
