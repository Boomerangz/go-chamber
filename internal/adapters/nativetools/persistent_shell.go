package nativetools

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
)

type exitCodeError struct {
	code int
	msg  string
}

func (e exitCodeError) ExitCode() int { return e.code }
func (e exitCodeError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("exit status %d", e.code)
}

type persistentShell struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	pr       io.Closer
	lines    chan shellLine
	stopCh   chan struct{}
	stopOnce sync.Once
	doneCh   chan struct{}
	waitMu   sync.Mutex
	reaped   bool
	err      error
}

type shellLine struct {
	text    string
	partial bool
	eof     bool
	err     error
}

func (t *Tools) Close() error {
	t.shellMu.Lock()
	sh := t.persistent
	t.persistent = nil
	t.shellMu.Unlock()
	if sh != nil {
		sh.kill()
	}
	return nil
}

func (t *Tools) runPersistentShell(ctx context.Context, command string, seconds, limit int) (string, error) {
	if command == "" {
		return "", errors.New("command required")
	}
	if strings.ContainsRune(command, 0) {
		return "", errors.New("command contains NUL byte")
	}
	if seconds == 0 {
		seconds = 120
	}
	if seconds < 1 || seconds > 600 {
		return "", errors.New("timeout must be between 1 and 600 seconds")
	}

	escaped, err := escapeBashDollarQuoted(command)
	if err != nil {
		return "", err
	}

	t.shellMu.Lock()
	defer t.shellMu.Unlock()

	if t.persistent == nil {
		sh, startErr := t.startPersistentShell()
		if startErr != nil {
			return "", startErr
		}
		t.persistent = sh
	}
	sh := t.persistent

	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)
	nonce := hex.EncodeToString(nonceBytes)
	startMarker := "\x1e" + nonce + "-start\x1e"
	endPrefix := "\x1e" + nonce + "-end:"

	line := fmt.Sprintf("printf '\\x1e%s-start\\x1e\\n'; eval -- $'%s' </dev/null; __status=$?; printf '\\x1e%s-end:%%d\\x1e\\n' \"$__status\"\n", nonce, escaped, nonce)
	if _, err := io.WriteString(sh.stdin, line); err != nil {
		sh.kill()
		t.persistent = nil
		return "", fmt.Errorf("persistent shell write failed (reset): %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()

	output := t.foregroundOutput(command, limit)
	started := false
	carry := ""
	const markerTailBytes = 64

	finishIfEndMarker := func(text string) (bool, string, error) {
		prefix, rest, found := strings.Cut(text, endPrefix)
		if !found || !strings.HasSuffix(rest, "\x1e") {
			return false, "", nil
		}
		if prefix != "" {
			_, _ = output.Write([]byte(prefix))
		}
		codeStr := strings.TrimSuffix(rest, "\x1e")
		code, convErr := strconv.Atoi(codeStr)
		if convErr != nil {
			code = 1
		}
		out := strings.TrimSuffix(output.text(), "\n")
		if code != 0 {
			return true, out, exitCodeError{code: code}
		}
		return true, out, nil
	}

	for {
		select {
		case item, ok := <-sh.lines:
			if !ok || item.eof {
				sh.kill()
				t.persistent = nil
				code := sh.waitCode()
				if started && carry != "" {
					_, _ = output.Write([]byte(carry))
				}
				out := strings.TrimSuffix(output.text(), "\n")
				return out, exitCodeError{
					code: code,
					msg:  fmt.Sprintf("[shell exited: code %d; the next bash call starts fresh in %s]", code, t.Cwd),
				}
			}
			chunk := carry + item.text
			carry = ""
			if item.partial {
				// Hold back a small tail so a sentinel split across a 32 KiB read
				// boundary is reassembled with the next fragment.
				if !started {
					if idx := strings.Index(chunk, startMarker); idx >= 0 {
						started = true
						chunk = chunk[idx+len(startMarker):]
					} else {
						if len(chunk) > markerTailBytes {
							carry = chunk[len(chunk)-markerTailBytes:]
						} else {
							carry = chunk
						}
						continue
					}
				}
				if done, out, runErr := finishIfEndMarker(chunk); done {
					return out, runErr
				}
				if len(chunk) > markerTailBytes {
					_, _ = output.Write([]byte(chunk[:len(chunk)-markerTailBytes]))
					carry = chunk[len(chunk)-markerTailBytes:]
				} else {
					carry = chunk
				}
				continue
			}
			stripped := strings.TrimSuffix(chunk, "\n")
			if !started {
				if stripped == startMarker || strings.HasSuffix(stripped, startMarker) {
					started = true
				}
				continue
			}
			if done, out, runErr := finishIfEndMarker(stripped); done {
				return out, runErr
			}
			_, _ = output.Write([]byte(chunk))

		case <-runCtx.Done():
			sh.kill()
			t.persistent = nil
			if started && carry != "" {
				_, _ = output.Write([]byte(carry))
			}
			out := strings.TrimSuffix(output.text(), "\n")
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			return out, fmt.Errorf("bash command timed out after %ds (shell reset)", seconds)
		}
	}
}

func (t *Tools) startPersistentShell() (*persistentShell, error) {
	cmd := exec.Command("/bin/bash", "-s")
	cmd.Dir = t.Cwd
	if t.StandaloneChat {
		cwd, err := filepath.EvalSymlinks(t.Cwd)
		if err != nil {
			return nil, err
		}
		cmd.Env = append(cmd.Environ(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(cwd))
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pr.Close()
		_ = pw.Close()
		return nil, err
	}
	_ = pw.Close()

	sh := &persistentShell{
		cmd:    cmd,
		stdin:  stdin,
		pr:     pr,
		lines:  make(chan shellLine, 64),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}

	go func() {
		defer close(sh.lines)
		defer func() { _ = pr.Close() }()
		reader := bufio.NewReaderSize(pr, 32<<10)
		for {
			frag, readErr := reader.ReadSlice('\n')
			partial := errors.Is(readErr, bufio.ErrBufferFull)
			if len(frag) > 0 {
				select {
				case sh.lines <- shellLine{text: string(frag), partial: partial}:
				case <-sh.stopCh:
					return
				}
			}
			if partial {
				continue
			}
			if readErr != nil {
				select {
				case sh.lines <- shellLine{eof: true, err: readErr}:
				case <-sh.stopCh:
				}
				return
			}
		}
	}()

	go func() {
		err := cmd.Wait()
		sh.waitMu.Lock()
		sh.reaped = true
		sh.err = err
		sh.waitMu.Unlock()
		close(sh.doneCh)
	}()

	return sh, nil
}

func (s *persistentShell) kill() {
	s.stopOnce.Do(func() { close(s.stopCh) })
	_ = s.stdin.Close()
	s.waitMu.Lock()
	if !s.reaped && s.cmd != nil && s.cmd.Process != nil {
		_ = procgroup.Kill(s.cmd.Process, syscall.SIGKILL)
	}
	s.waitMu.Unlock()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-s.doneCh:
	case <-timer.C:
		if s.pr != nil {
			// Unblock the reader goroutine if a descendant kept stdout open.
			_ = s.pr.Close()
		}
	}
}

func (s *persistentShell) waitCode() int {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-s.doneCh:
	case <-timer.C:
		return 1
	}
	s.waitMu.Lock()
	err := s.err
	s.waitMu.Unlock()
	if err == nil {
		return 0
	}
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
}

func escapeBashDollarQuoted(s string) (string, error) {
	var sb strings.Builder
	sb.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case 0:
			return "", errors.New("command contains NUL byte")
		case '\\':
			sb.WriteString(`\\`)
		case '\'':
			sb.WriteString(`\'`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		default:
			sb.WriteByte(s[i])
		}
	}
	return sb.String(), nil
}
