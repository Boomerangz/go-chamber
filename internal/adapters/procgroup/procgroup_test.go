package procgroup

import (
	"os"
	"syscall"
	"testing"
)

func TestKillGuardsInvalidProcessAndPID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		proc *os.Process
	}{
		{name: "nil process", proc: nil},
		{name: "pid zero", proc: &os.Process{Pid: 0}},
		{name: "pid one", proc: &os.Process{Pid: 1}},
		{name: "negative pid", proc: &os.Process{Pid: -42}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := Kill(tc.proc, syscall.SIGKILL); err != nil {
				t.Fatalf("Kill(%v) returned error %v, want nil", tc.proc, err)
			}
		})
	}
}

func TestKillPIDGuardsInvalidPID(t *testing.T) {
	t.Parallel()

	for _, pid := range []int{-100, -1, 0, 1} {
		if err := KillPID(pid, syscall.SIGKILL); err != nil {
			t.Fatalf("KillPID(%d) returned error %v, want nil", pid, err)
		}
	}
}
