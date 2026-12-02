package pty

import (
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A session that cannot be reattached must not stop the rest.
func TestTmuxRestoreGoesOnPastAFailedAttach(t *testing.T) {
	tx := newTmux(t)
	for _, id := range []string{"r1", "r2", "r3"} {
		p, _ := startTmux(t, tx, id, t.TempDir())
		p.Remember(termOf(id))
		_ = p.Detach()
	}
	boom := errors.New("no pty left")
	attach := func(name string, cols, rows uint16) (*tmuxPTY, error) {
		if name == tmuxPrefix+"r2" {
			return nil, boom
		}
		return tx.attach(name, cols, rows, nil)
	}
	got, err := tx.restore(80, 24, attach)
	t.Cleanup(func() {
		for _, r := range got {
			_ = r.PTY.Close()
		}
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the failed attach reported", err)
	}
	ids := map[string]bool{}
	for _, r := range got {
		ids[string(r.Term.ID)] = true
	}
	if len(got) != 2 || !ids["r1"] || !ids["r3"] {
		t.Fatalf("restored %v, want r1 and r3", ids)
	}
}

func termOf(id string) domain.Terminal {
	return domain.Terminal{ID: domain.TerminalID(id), Cwd: "/tmp", Shell: "/bin/sh", Status: domain.TerminalRunning}
}
