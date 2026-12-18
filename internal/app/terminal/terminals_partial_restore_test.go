package terminal

import (
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type partlyRestoringFactory struct {
	*persistentFactory
	err error
}

func (f partlyRestoringFactory) Restore(cols, rows uint16) ([]RestoredTerminal, error) {
	got, _ := f.persistentFactory.Restore(cols, rows)
	return got, f.err
}

// One shell that cannot be reattached must not cost the others.
func TestRestoreKeepsTheShellsItGotBackWhenOneFails(t *testing.T) {
	pf := &persistentFactory{}
	boom := errors.New("attach gc-b: no pty")
	f := newTermFixture(t, func(c *TerminalsConfig) { c.PTYs = partlyRestoringFactory{pf, boom} })
	pf.survivors = []RestoredTerminal{{
		Term: domain.Terminal{ID: "a", Cwd: "/tmp", Shell: "/bin/sh", Status: domain.TerminalRunning},
		PTY:  &persistentPTY{fakePTY: newFakePTY()},
	}}
	if err := f.terms.Restore(); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the failure reported", err)
	}
	if _, err := f.terms.Get("a"); err != nil {
		t.Fatalf("restored shell dropped: %v", err)
	}
}
