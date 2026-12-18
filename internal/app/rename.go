package app

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// ErrTitleTooLong rejects names longer than maxTitle characters.
var ErrTitleTooLong = errors.New("title is too long")

const maxTitle = 200

// CleanTitle trims a title and rejects values exceeding maxTitle runes.
func CleanTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) > maxTitle {
		return "", ErrTitleTooLong
	}
	return title, nil
}

// RenameSession names a session. A blank title clears it, and the UI falls
// back to the agent's name; the first message no longer overrides a name.
func (m *Manager) RenameSession(ctx context.Context, id domain.SessionID, title string) (domain.SessionSnapshot, error) {
	title, err := CleanTitle(title)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	s.Rename(title)
	m.mu.Unlock()
	return m.announce(ctx, s)
}
