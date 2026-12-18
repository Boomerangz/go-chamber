// Package pty implements terminal.PTYFactory with login shells in
// pseudo-terminals (creack/pty).
package pty

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/igorzygin/go-chamber/internal/app/terminal"
)

type Factory struct {
	// KillAfter is how long Close waits after SIGHUP before SIGKILL;
	// 2s when zero.
	KillAfter time.Duration
}

func (fa Factory) Start(spec terminal.PTYSpec) (terminal.PTY, error) {
	args, env, cleanup, err := shellHooks(spec)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(spec.Shell, args...)
	cmd.Dir = spec.Cwd
	// For duplicate keys exec uses the last value, so these override ours.
	cmd.Env = append(os.Environ(), append(env, "TERM=xterm-256color", "COLORTERM=truecolor")...)
	sh, err := startShell(cmd, spec.Cols, spec.Rows, fa.KillAfter, cleanup)
	if err != nil {
		cleanup()
		return nil, err
	}
	return sh, nil
}

func startShell(cmd *exec.Cmd, cols, rows uint16, killAfter time.Duration, cleanup func()) (*shell, error) {
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	if killAfter == 0 {
		killAfter = 2 * time.Second
	}
	return &shell{f: f, cmd: cmd, killAfter: killAfter, members: sessionMembers, sameSession: inSession, signal: syscall.Kill, exited: make(chan struct{}), cleanup: cleanup}, nil
}

type shell struct {
	cleanup     func()
	cleanupOnce sync.Once
	f           *os.File
	cmd         *exec.Cmd
	killAfter   time.Duration
	members     func(sid int) ([]int, error)
	sameSession func(pid, sid int) bool
	// signal sends a signal to a session member; tests replace it.
	signal func(pid int, sig syscall.Signal) error

	exited    chan struct{}
	exitOnce  sync.Once
	closeOnce sync.Once
	closeErr  error
}

func (s *shell) Read(p []byte) (int, error)  { return s.f.Read(p) }
func (s *shell) Write(p []byte) (int, error) { return s.f.Write(p) }

func (s *shell) Resize(cols, rows uint16) error {
	return pty.Setsize(s.f, &pty.Winsize{Cols: cols, Rows: rows})
}

func (s *shell) Wait() (int, error) {
	err := s.cmd.Wait()
	s.cleanHooks()
	s.exitOnce.Do(func() { close(s.exited) })
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func (s *shell) cleanHooks() {
	s.cleanupOnce.Do(func() {
		if s.cleanup != nil {
			s.cleanup()
		}
	})
}

// Close releases the terminal. Closing a live terminal hangs up its whole
// session, as a terminal emulator closing its window does: interactive
// shells are meant to pass SIGHUP on to their jobs but don't reliably (bash
// sometimes dies first), so every process of the session gets it directly;
// nohup'd ones ignore it and survive. A shell still running after killAfter
// is killed; that needs Wait to be running. A shell that already exited on
// its own leaves its background jobs alone, as in a real terminal.
func (s *shell) Close() error {
	s.closeOnce.Do(func() {
		if !s.hasExited() {
			s.hangup()
		}
		s.closeErr = s.f.Close()
		go func() {
			select {
			case <-s.exited:
			case <-time.After(s.killAfter):
				_ = s.cmd.Process.Kill()
			}
			s.cleanHooks()
		}()
	})
	return s.closeErr
}

func (s *shell) hasExited() bool {
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

// hangup sends SIGHUP to the shell and every process in its session. The
// shell leads the session (pty starts it with setsid), so the session id is
// its pid.
//
// The shell is signalled through os.Process, which refuses once Wait has
// reaped it: its pid, and the session id with it, may then belong to
// someone else, so nothing is signalled at all. On Linux Go signals through
// a pidfd; elsewhere it marks the process done right after wait4 returns,
// which leaves a window of a few instructions instead of the time Wait
// spent removing hook files before it said the shell exited. While the session has members the kernel keeps its id
// from being reused, and each member is checked again right before.
func (s *shell) hangup() {
	sid := s.cmd.Process.Pid
	if sid <= 1 {
		return
	}
	if err := s.cmd.Process.Signal(syscall.SIGHUP); err != nil {
		return
	}
	pids, _ := s.members(sid)
	for _, pid := range pids {
		// pid 0, 1 and negative pids mean a group, init or everyone.
		if pid <= 1 || pid == sid {
			continue
		}
		// A wrong member list must never hang up processes outside this
		// terminal.
		if s.sameSession(pid, sid) {
			_ = s.signal(pid, syscall.SIGHUP)
		}
	}
}

// inSession reports whether pid is in session sid right now.
func inSession(pid, sid int) bool {
	got, err := unix.Getsid(pid)
	return err == nil && got == sid
}
