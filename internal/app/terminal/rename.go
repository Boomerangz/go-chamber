package terminal

import (
	"path/filepath"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

// Rename names a terminal; a blank title restores its folder name.
func (t *Terminals) Rename(id domain.TerminalID, title string) (domain.Terminal, error) {
	title, err := app.CleanTitle(title)
	if err != nil {
		return domain.Terminal{}, err
	}
	rt, err := t.find(id)
	if err != nil {
		return domain.Terminal{}, err
	}
	rt.mu.Lock()
	if title == "" {
		title = filepath.Base(rt.term.Cwd)
	}
	rt.term.Title = title
	term := rt.term
	rt.mu.Unlock()
	rt.remember()
	return term, nil
}
