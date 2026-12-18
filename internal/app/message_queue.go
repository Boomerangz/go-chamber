package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type QueueState string

const (
	QueueWaiting QueueState = "queued"
	QueueSending QueueState = "sending"
	QueueFailed  QueueState = "failed"
)

var (
	ErrInvalidQueuedMessage  = errors.New("a Native session and a message or attachment are required")
	ErrQueuedMessageNotFound = errors.New("queued message not found")
	ErrQueuedMessageSending  = errors.New("the queued message is already being sent")
)

type QueuedMessage struct {
	ID         string
	Text       string
	Images     []Image
	State      QueueState
	Error      string
	Scheduled  bool
	GoalBudget *int64
	Model      string
	Effort     string
}

type MessageQueueRepo interface {
	AddQueuedMessage(context.Context, domain.SessionID, QueuedMessage) error
	ListQueuedMessages(context.Context, domain.SessionID) ([]QueuedMessage, error)
	TakeQueuedMessage(context.Context, domain.SessionID, string) (*QueuedMessage, error)
	ClaimQueuedMessage(context.Context, domain.SessionID) (*QueuedMessage, error)
	FinishQueuedMessage(context.Context, domain.SessionID, string, QueueState, string) error
	RecoverQueuedMessages(context.Context) error
	QueuedSessionIDs(context.Context) ([]domain.SessionID, error)
	ScheduledMessageCurrent(context.Context, domain.SessionID, string, string) (bool, error)
	CancelScheduledMessages(context.Context, domain.SessionID, string) (bool, error)
}

type MessageQueue struct {
	ctx      context.Context
	sessions *Manager
	repo     MessageQueueRepo
	mu       sync.Mutex
	wakes    map[domain.SessionID]*queueWake
}

type queueWake struct {
	running bool
	again   bool
}

func NewMessageQueue(ctx context.Context, sessions *Manager, repo MessageQueueRepo) *MessageQueue {
	return &MessageQueue{ctx: ctx, sessions: sessions, repo: repo, wakes: make(map[domain.SessionID]*queueWake)}
}

func (q *MessageQueue) Restore() error {
	if err := q.repo.RecoverQueuedMessages(q.ctx); err != nil {
		return err
	}
	ids, err := q.repo.QueuedSessionIDs(q.ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		q.wake(id, true)
	}
	return nil
}

func (q *MessageQueue) Add(ctx context.Context, id domain.SessionID, text string, images []Image) (QueuedMessage, error) {
	session, err := q.sessions.GetSession(ctx, id)
	if err != nil {
		return QueuedMessage{}, err
	}
	if session.Agent != domain.AgentNative || (strings.TrimSpace(text) == "" && len(images) == 0) {
		return QueuedMessage{}, ErrInvalidQueuedMessage
	}
	message := QueuedMessage{ID: randomID(), Text: text, Images: images, State: QueueWaiting}
	if err := q.repo.AddQueuedMessage(ctx, id, message); err != nil {
		return QueuedMessage{}, err
	}
	q.changed(id)
	q.wake(id, true)
	return message, nil
}

func (q *MessageQueue) List(ctx context.Context, id domain.SessionID) ([]QueuedMessage, error) {
	return q.repo.ListQueuedMessages(ctx, id)
}

func (q *MessageQueue) Take(ctx context.Context, id domain.SessionID, key string) (*QueuedMessage, error) {
	message, err := q.repo.TakeQueuedMessage(ctx, id, key)
	if err == nil {
		q.changed(id)
		q.wake(id, true)
	}
	return message, err
}

func (q *MessageQueue) Watch(events <-chan domain.Event) {
	for {
		select {
		case <-q.ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			switch event.Type {
			case domain.EventTurnEnded, domain.EventSessionState, domain.EventSessionRemoved:
				q.wake(event.SessionID, false)
			case domain.EventAutoReviewFinished:
				q.wake(event.SessionID, false)
				if event.Review != nil {
					q.wake(event.Review.SourceID, false)
				}
			}
		}
	}
}

func (q *MessageQueue) wake(id domain.SessionID, newMessage bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	wake := q.wakes[id]
	if wake == nil {
		if !newMessage {
			return
		}
		wake = &queueWake{}
		q.wakes[id] = wake
	}
	if wake.running {
		wake.again = true
		return
	}
	wake.running = true
	go q.drain(id, wake)
}

// drain coalesces concurrent wakes, including a turn that settles while its
// queue entry is still being recorded as delivered.
func (q *MessageQueue) drain(id domain.SessionID, wake *queueWake) {
	for {
		keep := q.deliver(id)
		q.mu.Lock()
		if wake.again && q.ctx.Err() == nil {
			wake.again = false
			q.mu.Unlock()
			continue
		}
		if keep {
			wake.running = false
		} else {
			delete(q.wakes, id)
		}
		q.mu.Unlock()
		return
	}
}

func (q *MessageQueue) deliver(id domain.SessionID) bool {
	for q.ctx.Err() == nil {
		ready, err := q.sessions.readyForQueuedMessage(q.ctx, id)
		if err != nil || !ready {
			q.cancelUnavailableScheduledMessages(id)
		}
		if err != nil {
			q.report(id, err)
			return !errors.Is(err, ErrSessionNotFound)
		}
		if !ready {
			return true
		}
		message, err := q.repo.ClaimQueuedMessage(q.ctx, id)
		if err != nil || message == nil {
			q.report(id, err)
			return err != nil
		}
		q.changed(id)
		recorded := false
		err = q.send(id, message, inputOptions{onRecorded: func() { recorded = true }})
		state, reason := QueueState(""), ""
		if err != nil {
			state, reason = QueueFailed, err.Error()
			if !recorded && (errors.Is(err, domain.ErrSessionBusy) || errors.Is(err, domain.ErrInvalidTransition) || errors.Is(err, ErrAutoReviewOwnsSession)) {
				state, reason = QueueWaiting, ""
			}
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(q.ctx), 5*time.Second)
		saveErr := q.repo.FinishQueuedMessage(ctx, id, message.ID, state, reason)
		cancel()
		if saveErr != nil {
			q.report(id, saveErr)
			return false
		}
		q.changed(id)
		if state == QueueWaiting || (state == QueueFailed && !message.Scheduled) {
			return state == QueueWaiting
		}
	}
	return false
}

func (q *MessageQueue) send(id domain.SessionID, message *QueuedMessage, options inputOptions) error {
	ctx := q.ctx
	if message.Scheduled {
		target, err := q.scheduledTarget(ctx, id)
		if err != nil {
			return err
		}
		current, err := q.repo.ScheduledMessageCurrent(ctx, id, message.ID, target.Cwd)
		if err != nil {
			return err
		}
		if !current {
			return errors.New("the scheduled task was removed or its target changed")
		}
		ctx = WithOrigin(ctx, domain.OriginScheduled)
		options.messageID = domain.ItemID(message.ID)
		if message.Model != "" {
			profile, err := q.sessions.resolveNativeTurnModel(ctx, id, message.Model, message.Effort)
			if err != nil {
				return err
			}
			ctx = context.WithValue(ctx, nativeTurnModelKey{}, profile)
		}
		if message.GoalBudget != nil {
			return q.sessions.changeNativeGoal(ctx, id, GoalCommand{Kind: "set", Objective: message.Text, Budget: *message.GoalBudget}, nil, options)
		}
	}
	return q.sessions.sendInput(ctx, id, message.Text, message.Images, options)
}

func (q *MessageQueue) scheduledTarget(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	session, err := q.sessions.GetSession(ctx, id)
	if err != nil {
		return session, err
	}
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() || session.FolderGone || (session.Worktree != nil && session.Worktree.Removed) {
		return session, fmt.Errorf("%w: choose an available Native session", ErrInvalidScheduledTask)
	}
	return session, nil
}

func (q *MessageQueue) cancelUnavailableScheduledMessages(id domain.SessionID) {
	_, err := q.scheduledTarget(q.ctx, id)
	if !errors.Is(err, ErrInvalidScheduledTask) && !errors.Is(err, ErrSessionNotFound) {
		return
	}
	changed, cancelErr := q.repo.CancelScheduledMessages(q.ctx, id, err.Error())
	q.report(id, cancelErr)
	if changed {
		q.changed(id)
	}
}

func (m *Manager) readyForQueuedMessage(ctx context.Context, id domain.SessionID) (bool, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := s.Snapshot()
	return snap.Agent == domain.AgentNative && snap.ArchivedAt.IsZero() && s.Workable() == nil &&
		(snap.Status == domain.StatusIdle || snap.Status == domain.StatusDetached) && snap.BackgroundTasks == 0 && m.reviewOwners[id] == "", nil
}

// ResolveTurnModel validates a model/effort override for a queued Native turn.
func (q *MessageQueue) ResolveTurnModel(ctx context.Context, id domain.SessionID, model, effort string) error {
	_, err := q.sessions.resolveNativeTurnModel(ctx, id, model, effort)
	return err
}

// NotifyScheduled refreshes queue listeners and wakes the dispatcher for id.
func (q *MessageQueue) NotifyScheduled(id domain.SessionID) {
	q.changed(id)
	q.wake(id, true)
}

// ScheduledTarget validates and returns a session eligible for scheduled dispatch.
func (q *MessageQueue) ScheduledTarget(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	return q.scheduledTarget(ctx, id)
}

func (q *MessageQueue) changed(id domain.SessionID) {
	q.sessions.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventMessageQueueChanged})
}

func (q *MessageQueue) report(id domain.SessionID, err error) {
	if err != nil && !errors.Is(err, ErrSessionNotFound) && q.sessions.cfg.Logf != nil {
		q.sessions.cfg.Logf("session %s: message queue: %v", id, err)
	}
}
