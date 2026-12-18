package sessionio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	maxSessionMessageBytes = 8 << 10 // 8 KiB
	sessionMsgBurst        = 5
	sessionMsgRefillPerSec = 10.0 / 60.0 // 10 messages / minute
)

var (
	ErrSessionMessageSelf           = errors.New("cannot send a session message to self")
	ErrSessionMessageReadOnly       = errors.New("read-only sessions cannot send messages to other sessions")
	ErrSessionMessageTargetNotFound = errors.New("target session not found")
	ErrSessionMessageArchived       = errors.New("target session is archived; unarchive it first")
	ErrSessionMessageSubagent       = errors.New("cannot message a subagent directly; use send_agent")
	ErrSessionMessageRateLimited    = errors.New("session message rate limit exceeded")
)

type SessionMessageTargets interface {
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	Steer(ctx context.Context, id domain.SessionID, text string) error
}

type SessionAutoReviewChecker interface {
	IsAutoReviewed(id domain.SessionID) bool
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

type SessionMessages struct {
	targets SessionMessageTargets
	newID   func() string
	now     func() time.Time

	mu      sync.Mutex
	buckets map[domain.SessionID]*tokenBucket
}

func NewSessionMessages(targets SessionMessageTargets, newID func() string, now func() time.Time) *SessionMessages {
	if newID == nil {
		newID = func() string {
			var b [8]byte
			_, _ = rand.Read(b[:])
			return hex.EncodeToString(b[:])
		}
	}
	if now == nil {
		now = time.Now
	}
	return &SessionMessages{
		targets: targets,
		newID:   newID,
		now:     now,
		buckets: make(map[domain.SessionID]*tokenBucket),
	}
}

func (s *SessionMessages) Send(ctx context.Context, from, to domain.SessionID, text string) (domain.ItemID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", errors.New("message text is required")
	}
	if len(text) > maxSessionMessageBytes {
		return "", fmt.Errorf("message exceeds %d bytes", maxSessionMessageBytes)
	}
	if from == "" || to == "" {
		return "", errors.New("from and to session IDs are required")
	}
	if from == to {
		return "", ErrSessionMessageSelf
	}

	sender, err := s.targets.GetSession(ctx, from)
	if err != nil {
		return "", err
	}
	if sender.PermissionMode == "read-only" || sender.PermissionMode == "plan" {
		return "", ErrSessionMessageReadOnly
	}

	target, err := s.targets.GetSession(ctx, to)
	if err != nil {
		if errors.Is(err, app.ErrSessionNotFound) {
			return "", ErrSessionMessageTargetNotFound
		}
		return "", err
	}
	if !target.ArchivedAt.IsZero() {
		return "", ErrSessionMessageArchived
	}
	if target.ParentID != "" {
		return "", ErrSessionMessageSubagent
	}
	if target.FolderGone {
		return "", domain.ErrFolderGone
	}
	if checker, ok := s.targets.(SessionAutoReviewChecker); ok && checker.IsAutoReviewed(to) {
		return "", app.ErrAutoReviewOwnsSession
	}

	if retryAfter, ok := s.takeToken(from); !ok {
		return "", fmt.Errorf("%w: retry after %s", ErrSessionMessageRateLimited, retryAfter.Round(time.Second))
	}

	formatted := fmt.Sprintf("Session %s sent a message:\n\n%s", from, text)
	sendCtx := app.WithSender(app.WithOrigin(ctx, domain.OriginSession), from)
	if err := s.targets.Steer(sendCtx, to, formatted); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("session message delivery outcome unknown; do not retry automatically: %w", err)
		}
		return "", err
	}
	return domain.ItemID(s.newID()), nil
}

func (s *SessionMessages) takeToken(from domain.SessionID) (time.Duration, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, bucket := range s.buckets {
		if id != from && now.Sub(bucket.last) > 10*time.Minute {
			delete(s.buckets, id)
		}
	}
	b := s.buckets[from]
	if b == nil {
		b = &tokenBucket{tokens: sessionMsgBurst, last: now}
		s.buckets[from] = b
	} else {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens = min(float64(sessionMsgBurst), b.tokens+elapsed*sessionMsgRefillPerSec)
			b.last = now
		}
	}
	if b.tokens < 1 {
		need := (1 - b.tokens) / sessionMsgRefillPerSec
		return time.Duration(need * float64(time.Second)), false
	}
	b.tokens--
	return 0, true
}
