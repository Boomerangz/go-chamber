package hostmonitor

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessNameHelper(t *testing.T) {
	if os.Getenv("GO_CHAMBER_MONITOR_HELPER") != "1" {
		return
	}
	if _, err := os.Stdout.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	_, _ = os.Stdin.Read(b[:])
}

func TestReadHostUsesExecutableName(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	const name = "monitor-long-executable-name"
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, binary, 0700); err != nil {
		t.Fatal(err)
	}
	for _, argv0 := range []string{path, name + " secret-sentinel"} {
		t.Run(filepath.Base(argv0), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path, "-test.run=^TestProcessNameHelper$")
			cmd.Args[0] = argv0
			cmd.Env = append(os.Environ(), "GO_CHAMBER_MONITOR_HELPER=1")
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = input.Close()
				if err := cmd.Wait(); err != nil {
					t.Error(err)
				}
			}()
			var ready [1]byte
			if _, err := io.ReadFull(output, ready[:]); err != nil {
				t.Fatal(err)
			}
			s, err := readHost(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range s.processes {
				if p.pid == int32(cmd.Process.Pid) {
					if p.name != name {
						t.Fatalf("name = %q, want executable basename %q", p.name, name)
					}
					return
				}
			}
			t.Fatal("helper missing from process sample")
		})
	}
}
