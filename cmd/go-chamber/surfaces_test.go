package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestExecuteUnknownSubcommandAndHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := execute(context.Background(), []string{"unknown-cmd"}, strings.NewReader(""), &out, &errBuf)
	if code != 2 {
		t.Fatalf("unknown subcommand exit = %d, want 2 (stderr: %s)", code, errBuf.String())
	}
	if out.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", out.String())
	}
}

func TestExecuteRunValidationAndLockConflict(t *testing.T) {
	dataDir := t.TempDir()
	// Missing prompt -> exit 2
	var out, errBuf bytes.Buffer
	code := execute(context.Background(), []string{"run", "-data", dataDir, "-agent", "native"}, strings.NewReader("   "), &out, &errBuf)
	if code != 2 {
		t.Fatalf("empty prompt exit = %d, want 2", code)
	}

	// Lock conflict -> exit 3
	lk, err := lockDataDir(dataDir)
	if err != nil {
		t.Fatalf("acquireLock: %v", err)
	}
	defer func() { _ = lk.Close() }()

	out.Reset()
	errBuf.Reset()
	code = execute(context.Background(), []string{"run", "-data", dataDir, "-agent", "native", "hello"}, strings.NewReader(""), &out, &errBuf)
	if code != 3 {
		t.Fatalf("lock conflict exit = %d, want 3 (stderr: %s)", code, errBuf.String())
	}
}

func TestExecuteACPAndRPCPureStdout(t *testing.T) {
	t.Run("acp", func(t *testing.T) {
		dataDir := t.TempDir()
		workDir := t.TempDir()
		inR, inW := io.Pipe()
		var out, errBuf bytes.Buffer

		done := make(chan int, 1)
		go func() {
			done <- execute(context.Background(), []string{"acp", "-data", dataDir, "-no-claude", "-no-opencode"}, inR, &out, &errBuf)
		}()

		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`+"\n")
		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":`+jsonString(workDir)+`}}`+"\n")
		_ = inW.Close()

		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("acp exit = %d, stderr = %s", code, errBuf.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("acp timed out")
		}

		sc := bufio.NewScanner(&out)
		var lines int
		for sc.Scan() {
			lines++
			var obj map[string]any
			if err := json.Unmarshal(sc.Bytes(), &obj); err != nil {
				t.Fatalf("non-JSON on acp stdout: %q (%v)", sc.Text(), err)
			}
		}
		if lines != 2 {
			t.Fatalf("acp stdout lines = %d, want 2; raw=%s", lines, out.String())
		}
	})

	t.Run("rpc", func(t *testing.T) {
		dataDir := t.TempDir()
		workDir := t.TempDir()
		inR, inW := io.Pipe()
		var out, errBuf bytes.Buffer

		done := make(chan int, 1)
		go func() {
			done <- execute(context.Background(), []string{"rpc", "-data", dataDir, "-no-claude", "-no-opencode"}, inR, &out, &errBuf)
		}()

		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`+"\n")
		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"session.create","params":{"agent":"native","cwd":`+jsonString(workDir)+`}}`+"\n")
		_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":3,"method":"shutdown","params":{}}`+"\n")
		_ = inW.Close()

		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("rpc exit = %d, stderr = %s", code, errBuf.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("rpc timed out")
		}

		sc := bufio.NewScanner(&out)
		var lines int
		for sc.Scan() {
			lines++
			var obj map[string]any
			if err := json.Unmarshal(sc.Bytes(), &obj); err != nil {
				t.Fatalf("non-JSON on rpc stdout: %q (%v)", sc.Text(), err)
			}
		}
		if lines != 3 {
			t.Fatalf("rpc stdout lines = %d, want 3; raw=%s", lines, out.String())
		}
	})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
