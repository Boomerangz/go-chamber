package knowledge

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const MaxFeedbackNoteBytes = 8 << 10 // 8192 bytes UTF-8

var (
	ErrFeedbackInvalid      = errors.New("invalid feedback rating or empty payload")
	ErrFeedbackNoteTooLarge = errors.New("feedback note exceeds 8192 bytes")
	ErrFeedbackTarget       = errors.New("feedback target must be a completed assistant message")
	ErrFeedbackNotFound     = errors.New("feedback target item not found")
)

type FeedbackRepo interface {
	List(ctx context.Context, session domain.SessionID) ([]domain.FeedbackEntry, error)
	Put(ctx context.Context, entry domain.FeedbackEntry) (domain.FeedbackEntry, error)
	Delete(ctx context.Context, session domain.SessionID, target domain.FeedbackTarget, itemID domain.ItemID) error
}

type FeedbackTargetReader interface {
	LatestItem(ctx context.Context, session domain.SessionID, itemID domain.ItemID) (*domain.Item, error)
}

type FeedbackBundle struct {
	Messages []domain.FeedbackEntry `json:"messages"`
	Session  *domain.FeedbackEntry  `json:"session,omitempty"`
}

type FeedbackSessionReader interface {
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
}

type Feedback struct {
	sessions FeedbackSessionReader
	repo     FeedbackRepo
	targets  FeedbackTargetReader
	now      func() time.Time
}

func NewFeedback(sessions FeedbackSessionReader, repo FeedbackRepo, targets FeedbackTargetReader, now func() time.Time) *Feedback {
	if now == nil {
		now = time.Now
	}
	return &Feedback{sessions: sessions, repo: repo, targets: targets, now: now}
}

func (f *Feedback) List(ctx context.Context, sessionID domain.SessionID) (FeedbackBundle, error) {
	if _, err := f.sessions.Get(ctx, sessionID); err != nil {
		return FeedbackBundle{}, err
	}
	entries, err := f.repo.List(ctx, sessionID)
	if err != nil {
		return FeedbackBundle{}, err
	}
	bundle := FeedbackBundle{Messages: []domain.FeedbackEntry{}}
	for _, e := range entries {
		e.SessionID = ""
		if e.Target == domain.FeedbackSession {
			cp := e
			bundle.Session = &cp
		} else {
			bundle.Messages = append(bundle.Messages, e)
		}
	}
	return bundle, nil
}

func (f *Feedback) PutMessage(ctx context.Context, sessionID domain.SessionID, itemID domain.ItemID, rating domain.FeedbackRating, note string) (domain.FeedbackEntry, error) {
	if _, err := f.sessions.Get(ctx, sessionID); err != nil {
		return domain.FeedbackEntry{}, err
	}
	if !rating.Valid(false) {
		return domain.FeedbackEntry{}, ErrFeedbackInvalid
	}
	cleanNote, err := validateFeedbackNote(note)
	if err != nil {
		return domain.FeedbackEntry{}, err
	}
	it, err := f.targets.LatestItem(ctx, sessionID, itemID)
	if err != nil {
		return domain.FeedbackEntry{}, err
	}
	if it == nil {
		return domain.FeedbackEntry{}, ErrFeedbackNotFound
	}
	if it.Kind != domain.ItemAssistantMessage || it.Status != domain.ItemCompleted {
		return domain.FeedbackEntry{}, ErrFeedbackTarget
	}
	now := f.now().UTC()
	return f.repo.Put(ctx, domain.FeedbackEntry{
		SessionID: sessionID,
		Target:    domain.FeedbackMessage,
		ItemID:    itemID,
		Rating:    rating,
		Note:      cleanNote,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

func (f *Feedback) DeleteMessage(ctx context.Context, sessionID domain.SessionID, itemID domain.ItemID) error {
	if _, err := f.sessions.Get(ctx, sessionID); err != nil {
		return err
	}
	return f.repo.Delete(ctx, sessionID, domain.FeedbackMessage, itemID)
}

func (f *Feedback) PutSession(ctx context.Context, sessionID domain.SessionID, rating domain.FeedbackRating, note string) (domain.FeedbackEntry, error) {
	if _, err := f.sessions.Get(ctx, sessionID); err != nil {
		return domain.FeedbackEntry{}, err
	}
	if !rating.Valid(true) {
		return domain.FeedbackEntry{}, ErrFeedbackInvalid
	}
	cleanNote, err := validateFeedbackNote(note)
	if err != nil {
		return domain.FeedbackEntry{}, err
	}
	if rating == domain.RatingNone && cleanNote == "" {
		return domain.FeedbackEntry{}, ErrFeedbackInvalid
	}
	now := f.now().UTC()
	return f.repo.Put(ctx, domain.FeedbackEntry{
		SessionID: sessionID,
		Target:    domain.FeedbackSession,
		Rating:    rating,
		Note:      cleanNote,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

func (f *Feedback) DeleteSession(ctx context.Context, sessionID domain.SessionID) error {
	if _, err := f.sessions.Get(ctx, sessionID); err != nil {
		return err
	}
	return f.repo.Delete(ctx, sessionID, domain.FeedbackSession, "")
}

func validateFeedbackNote(note string) (string, error) {
	trimmed := strings.TrimSpace(note)
	if !utf8.ValidString(trimmed) {
		return "", ErrFeedbackInvalid
	}
	if len(trimmed) > MaxFeedbackNoteBytes {
		return "", ErrFeedbackNoteTooLarge
	}
	return trimmed, nil
}
