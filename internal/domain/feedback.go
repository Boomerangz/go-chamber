package domain

import (
	"errors"
	"time"
)

type FeedbackTarget string

const (
	FeedbackMessage FeedbackTarget = "message"
	FeedbackSession FeedbackTarget = "session"
)

type FeedbackRating string

const (
	RatingNone FeedbackRating = ""
	RatingUp   FeedbackRating = "up"
	RatingDown FeedbackRating = "down"
)

var (
	ErrInvalidFeedback = errors.New("invalid feedback")
)

func (t FeedbackTarget) Valid() bool {
	return t == FeedbackMessage || t == FeedbackSession
}

func (r FeedbackRating) Valid(allowEmpty bool) bool {
	if r == RatingUp || r == RatingDown {
		return true
	}
	return allowEmpty && r == RatingNone
}

type FeedbackEntry struct {
	SessionID SessionID      `json:"sessionId,omitempty"`
	Target    FeedbackTarget `json:"target"`
	ItemID    ItemID         `json:"itemId,omitempty"`
	Rating    FeedbackRating `json:"rating,omitempty"`
	Note      string         `json:"note,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}
