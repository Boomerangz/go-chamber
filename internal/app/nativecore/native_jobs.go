package nativecore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrJobNotFound = app.ErrJobNotFound
var errJobWaitYielded = errors.New("job wait interrupted by a queued message")

const (
	maxActiveJobsPerOwner = 10
	maxJobsKeptPerOwner   = 20
	maxJobRingBytes       = 256 << 10
	maxJobInlineNotice    = 2048
	jobShutdownTimeout    = 3 * time.Second
)

type JobOutcome struct {
	Status   domain.JobStatus
	Detail   string
	ExitCode *int
}

type JobSpec struct {
	Owner         domain.SessionID
	Kind          string
	Label         string
	ReminderAfter time.Duration
	Run           func(context.Context, *JobSink) JobOutcome
}

type NativeJobStarter interface {
	StartJob(ctx context.Context, spec JobSpec) (domain.Job, error)
}

type JobsOwnerHooks struct {
	Publish         func([]domain.Job)
	TrackBackground func() func()
	Deliver         func(text string, done func())
}

type JobSink struct {
	mu         sync.Mutex
	buf        []byte
	total      int
	dropped    int
	cursor     int
	outputPath string
	notifyCh   chan struct{}
}

func newJobSink() *JobSink {
	return &JobSink{notifyCh: make(chan struct{}, 1)}
}

func (s *JobSink) Append(chunk string) {
	if chunk == "" {
		return
	}
	s.mu.Lock()
	s.total += len(chunk)
	s.buf = append(s.buf, chunk...)
	if len(s.buf) > maxJobRingBytes {
		excess := len(s.buf) - maxJobRingBytes
		for excess < len(s.buf) && !utf8.RuneStart(s.buf[excess]) {
			excess++
		}
		s.buf = append([]byte(nil), s.buf[excess:]...)
		s.dropped += excess
		s.cursor = max(0, s.cursor-excess)
	}
	s.mu.Unlock()
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *JobSink) SetOutputPath(path string) {
	s.mu.Lock()
	s.outputPath = path
	s.mu.Unlock()
}

func (s *JobSink) readDelta() (text string, dropped int, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursor < len(s.buf) {
		text = string(s.buf[s.cursor:])
		s.cursor = len(s.buf)
	}
	return text, s.dropped, s.outputPath
}

func (s *JobSink) takeForNotice() (text string, pending bool, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rem := s.buf[s.cursor:]
	if len(rem) > maxJobInlineNotice {
		return "", true, s.outputPath
	}
	s.cursor = len(s.buf)
	return string(rem), false, ""
}

func (s *JobSink) stats() (total, dropped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total, s.dropped
}

type jobEntry struct {
	owner              domain.SessionID
	job                domain.Job
	sink               *JobSink
	cancel             context.CancelFunc
	doneCh             chan struct{}
	mu                 sync.Mutex
	settled            bool
	killedByModel      bool
	collectedByModel   bool
	closedByOwner      bool
	activeWaiters      int
	waitGroups         map[*jobWaitGroup]struct{}
	reminder           *time.Timer
	reminderGeneration uint64
}

type jobWaitGroup struct {
	mu          sync.Mutex
	winner      *jobEntry
	closed      bool
	ownerClosed bool
	ready       chan struct{}
}

type ownerState struct {
	hooks JobsOwnerHooks
	order []string
}

type NativeJobs struct {
	mu     sync.Mutex
	owners map[domain.SessionID]*ownerState
	jobs   map[string]*jobEntry
	wg     sync.WaitGroup
}

func NewNativeJobs() *NativeJobs {
	return &NativeJobs{
		owners: map[domain.SessionID]*ownerState{},
		jobs:   map[string]*jobEntry{},
	}
}

func (n *NativeJobs) RegisterOwner(owner domain.SessionID, hooks JobsOwnerHooks) {
	if owner == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	st, ok := n.owners[owner]
	if !ok {
		st = &ownerState{}
		n.owners[owner] = st
	}
	st.hooks = hooks
}

func (n *NativeJobs) StartJob(ctx context.Context, spec JobSpec) (domain.Job, error) {
	if err := ctx.Err(); err != nil {
		return domain.Job{}, err
	}
	if spec.Owner == "" || strings.TrimSpace(spec.Kind) == "" || strings.TrimSpace(spec.Label) == "" || spec.Run == nil {
		return domain.Job{}, errors.New("invalid job spec")
	}
	if spec.ReminderAfter < 0 || spec.ReminderAfter > 604800*time.Second {
		return domain.Job{}, errors.New("invalid reminder delay")
	}
	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	id := spec.Kind + "-" + hex.EncodeToString(idBytes)

	n.mu.Lock()
	st, ok := n.owners[spec.Owner]
	if !ok {
		n.mu.Unlock()
		return domain.Job{}, errors.New("job owner is not registered")
	}
	active := 0
	for _, jid := range st.order {
		if e := n.jobs[jid]; e != nil && !e.snapshot().Terminal() {
			active++
		}
	}
	if active >= maxActiveJobsPerOwner {
		n.mu.Unlock()
		return domain.Job{}, fmt.Errorf("active background job limit (%d) reached; wait for or kill an existing job", maxActiveJobsPerOwner)
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	entry := &jobEntry{
		owner: spec.Owner,
		job: domain.Job{
			ID:        id,
			Kind:      spec.Kind,
			Label:     spec.Label,
			Status:    domain.JobRunning,
			StartedAt: time.Now().UTC(),
		},
		sink:   newJobSink(),
		cancel: cancel,
		doneCh: make(chan struct{}),
	}
	n.jobs[id] = entry
	if spec.ReminderAfter > 0 {
		n.scheduleReminderLocked(entry, spec.ReminderAfter)
	}
	st.order = append(st.order, id)
	n.evictLocked(st)
	hooks := st.hooks
	snap := entry.snapshot()
	list := n.listLocked(spec.Owner)
	n.mu.Unlock()

	var releaseBg func()
	if hooks.TrackBackground != nil {
		releaseBg = hooks.TrackBackground()
	}
	if hooks.Publish != nil {
		hooks.Publish(list)
	}

	n.wg.Go(func() {
		defer cancel()
		outcome := spec.Run(jobCtx, entry.sink)
		if outcome.Status == "" {
			outcome.Status = domain.JobCompleted
		}
		n.settle(entry, outcome, releaseBg)
	})

	return snap, nil
}

func (n *NativeJobs) settle(entry *jobEntry, outcome JobOutcome, releaseBg func()) {
	entry.mu.Lock()
	if entry.settled {
		entry.mu.Unlock()
		return
	}
	entry.settled = true
	entry.reminderGeneration++
	if entry.reminder != nil {
		entry.reminder.Stop()
		entry.reminder = nil
	}
	entry.job.Status = outcome.Status
	entry.job.Detail = outcome.Detail
	if outcome.ExitCode != nil {
		code := *outcome.ExitCode
		entry.job.ExitCode = &code
	}
	entry.job.FinishedAt = time.Now().UTC()
	entry.job.OutputBytes, entry.job.DroppedBytes = entry.sink.stats()
	skipNotify := entry.killedByModel || entry.collectedByModel || entry.closedByOwner || entry.activeWaiters > 0
	for group := range entry.waitGroups {
		group.mu.Lock()
		if !group.closed && group.winner == nil {
			group.winner = entry
			skipNotify = true
			close(group.ready)
		}
		group.mu.Unlock()
	}
	snap := entry.job
	close(entry.doneCh)
	entry.mu.Unlock()

	n.mu.Lock()
	st := n.owners[entry.owner]
	var hooks JobsOwnerHooks
	var list []domain.Job
	if st != nil {
		hooks = st.hooks
		list = n.listLocked(entry.owner)
	}
	n.mu.Unlock()

	if hooks.Publish != nil {
		hooks.Publish(list)
	}

	if skipNotify || hooks.Deliver == nil {
		if releaseBg != nil {
			releaseBg()
		}
		return
	}

	preview, pending, path := entry.sink.takeForNotice()
	var body strings.Builder
	fmt.Fprintf(&body, "<job id=%q status=%q", snap.ID, snap.Status)
	if snap.ExitCode != nil {
		fmt.Fprintf(&body, " exitCode=%d", *snap.ExitCode)
	} else if snap.Detail != "" {
		fmt.Fprintf(&body, " detail=%q", snap.Detail)
	}
	body.WriteString(">\n")
	if preview != "" {
		body.WriteString(preview)
		if !strings.HasSuffix(preview, "\n") {
			body.WriteByte('\n')
		}
	} else if pending {
		if path != "" {
			fmt.Fprintf(&body, "Read its output with job_output (full log: %s).\n", path)
		} else {
			body.WriteString("Read its output with job_output.\n")
		}
	}
	body.WriteString("</job>")
	hooks.Deliver(body.String(), releaseBg)
}

func (n *NativeJobs) WaitAny(ctx context.Context, owner domain.SessionID, ids []string, timeout time.Duration, yield <-chan struct{}) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if len(ids) == 0 || timeout <= 0 {
		return "", false, errors.New("job IDs and positive timeout are required")
	}
	group := &jobWaitGroup{ready: make(chan struct{})}
	n.mu.Lock()
	ownerState := n.owners[owner]
	entries := make([]*jobEntry, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		e := n.jobs[id]
		if e == nil || e.owner != owner {
			n.mu.Unlock()
			return "", false, ErrJobNotFound
		}
		entries = append(entries, e)
	}
	for _, e := range entries {
		e.mu.Lock()
		group.mu.Lock()
		if e.settled && group.winner == nil {
			group.winner = e
		}
		group.mu.Unlock()
		if e.waitGroups == nil {
			e.waitGroups = make(map[*jobWaitGroup]struct{})
		}
		e.waitGroups[group] = struct{}{}
		e.mu.Unlock()
	}
	n.mu.Unlock()
	defer func() {
		for _, e := range entries {
			e.mu.Lock()
			delete(e.waitGroups, group)
			e.mu.Unlock()
		}
	}()
	group.mu.Lock()
	already := group.winner != nil
	group.mu.Unlock()
	var waitErr error
	if !already {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-group.ready:
		case <-timer.C:
		case <-yield:
			waitErr = errJobWaitYielded
		case <-ctx.Done():
			waitErr = ctx.Err()
		}
	}
	group.mu.Lock()
	winner := group.winner
	ownerClosed := group.ownerClosed
	group.closed = true
	group.mu.Unlock()
	if ownerClosed {
		return "", false, ErrJobNotFound
	}
	if winner == nil {
		return "", false, waitErr
	}
	n.mu.Lock()
	ownerOpen := ownerState != nil && n.owners[owner] == ownerState
	n.mu.Unlock()
	if !ownerOpen {
		return "", false, ErrJobNotFound
	}
	out, _, err := winner.output(ctx, false, 0, nil)
	if err != nil {
		return "", false, err
	}
	return fmt.Sprintf("%s\n%s", winner.job.ID, out), true, nil
}

func (n *NativeJobs) Notify(owner domain.SessionID, id string, after time.Duration) (domain.Job, error) {
	if after <= 0 || after > 604800*time.Second {
		return domain.Job{}, errors.New("reminder delay must be between 1ms and 604800000ms")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	entry := n.jobs[id]
	if entry == nil || entry.owner != owner {
		return domain.Job{}, ErrJobNotFound
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.settled || entry.closedByOwner {
		return domain.Job{}, errors.New("job is already finished")
	}
	n.scheduleReminderLocked(entry, after)
	return entry.job, nil
}

func (n *NativeJobs) scheduleReminderLocked(entry *jobEntry, after time.Duration) {
	entry.reminderGeneration++
	gen := entry.reminderGeneration
	if entry.reminder != nil {
		entry.reminder.Stop()
	}
	entry.reminder = time.AfterFunc(after, func() {
		n.mu.Lock()
		entry.mu.Lock()
		if entry.settled || entry.closedByOwner || entry.reminderGeneration != gen {
			entry.mu.Unlock()
			n.mu.Unlock()
			return
		}
		entry.reminder = nil
		job := entry.job
		var deliver func(string, func())
		if st := n.owners[entry.owner]; st != nil {
			deliver = st.hooks.Deliver
		}
		entry.mu.Unlock()
		n.mu.Unlock()
		if deliver != nil {
			deliver(fmt.Sprintf("<job id=%q status=%q>Reminder: job is still running. Use job_output to inspect it.</job>", job.ID, job.Status), nil)
		}
	})
}

func (e *jobEntry) snapshot() domain.Job {
	e.mu.Lock()
	defer e.mu.Unlock()
	j := e.job
	if e.job.ExitCode != nil {
		c := *e.job.ExitCode
		j.ExitCode = &c
	}
	j.OutputBytes, j.DroppedBytes = e.sink.stats()
	return j
}

func (n *NativeJobs) Output(ctx context.Context, owner domain.SessionID, id string, wait bool, timeout time.Duration, yield <-chan struct{}) (string, bool, error) {
	n.mu.Lock()
	entry := n.jobs[id]
	if entry == nil || entry.owner != owner {
		n.mu.Unlock()
		return "", false, ErrJobNotFound
	}
	n.mu.Unlock()

	return entry.output(ctx, wait, timeout, yield)
}

func (entry *jobEntry) output(ctx context.Context, wait bool, timeout time.Duration, yield <-chan struct{}) (string, bool, error) {
	steered := false
	if wait && !entry.snapshot().Terminal() {
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		if timeout > 600*time.Second {
			timeout = 600 * time.Second
		}
		entry.mu.Lock()
		if !entry.settled {
			entry.activeWaiters++
			defer func() {
				entry.mu.Lock()
				entry.activeWaiters--
				entry.mu.Unlock()
			}()
		}
		entry.mu.Unlock()

		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-entry.doneCh:
		case <-timer.C:
		case <-yield:
			steered = true
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}

	delta, dropped, path := entry.sink.readDelta()
	entry.mu.Lock()
	if entry.settled {
		entry.collectedByModel = true
	}
	snap := entry.job
	entry.mu.Unlock()

	var sb strings.Builder
	if dropped > 0 {
		if path != "" {
			fmt.Fprintf(&sb, "[%d earlier bytes dropped from ring; full output: %s]\n", dropped, path)
		} else {
			fmt.Fprintf(&sb, "[%d earlier bytes dropped from ring]\n", dropped)
		}
	}
	if delta != "" {
		sb.WriteString(delta)
		if !strings.HasSuffix(delta, "\n") {
			sb.WriteByte('\n')
		}
	} else {
		sb.WriteString("(no new output)\n")
	}
	if steered && !snap.Terminal() {
		sb.WriteString("[status: running, user steered]")
	} else if snap.ExitCode != nil {
		fmt.Fprintf(&sb, "[status: %s, exitCode: %d]", snap.Status, *snap.ExitCode)
	} else if snap.Detail != "" {
		fmt.Fprintf(&sb, "[status: %s, detail: %s]", snap.Status, snap.Detail)
	} else {
		fmt.Fprintf(&sb, "[status: %s]", snap.Status)
	}
	return sb.String(), snap.Terminal(), nil
}

func (n *NativeJobs) List(owner domain.SessionID) []domain.Job {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.listLocked(owner)
}

func (n *NativeJobs) listLocked(owner domain.SessionID) []domain.Job {
	st := n.owners[owner]
	if st == nil || len(st.order) == 0 {
		return nil
	}
	out := make([]domain.Job, 0, len(st.order))
	for _, id := range st.order {
		if e := n.jobs[id]; e != nil {
			out = append(out, e.snapshot())
		}
	}
	return out
}

func (n *NativeJobs) Kill(owner domain.SessionID, id, reason string, byModel bool) (domain.Job, error) {
	n.mu.Lock()
	entry := n.jobs[id]
	if entry == nil || entry.owner != owner {
		n.mu.Unlock()
		return domain.Job{}, ErrJobNotFound
	}
	st := n.owners[owner]
	var hooks JobsOwnerHooks
	if st != nil {
		hooks = st.hooks
	}
	n.mu.Unlock()

	entry.mu.Lock()
	if byModel {
		entry.killedByModel = true
	}
	if !entry.settled && entry.job.Status == domain.JobRunning {
		entry.job.Status = domain.JobStopping
		if reason != "" {
			entry.job.Detail = reason
		}
	}
	snap := entry.job
	entry.mu.Unlock()

	entry.cancel()

	if hooks.Publish != nil {
		hooks.Publish(n.List(owner))
	}
	return snap, nil
}

func (n *NativeJobs) CloseOwner(owner domain.SessionID) {
	n.mu.Lock()
	st := n.owners[owner]
	if st == nil {
		n.mu.Unlock()
		return
	}
	var entries []*jobEntry
	for _, id := range st.order {
		if e := n.jobs[id]; e != nil {
			entries = append(entries, e)
		}
	}
	delete(n.owners, owner)
	for _, id := range st.order {
		delete(n.jobs, id)
	}
	n.mu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
		e.closedByOwner = true
		for group := range e.waitGroups {
			group.mu.Lock()
			if !group.closed && group.winner == nil {
				group.closed = true
				group.ownerClosed = true
				close(group.ready)
			}
			group.mu.Unlock()
		}
		e.reminderGeneration++
		if e.reminder != nil {
			e.reminder.Stop()
			e.reminder = nil
		}
		e.mu.Unlock()
		e.cancel()
	}
	deadline := time.NewTimer(jobShutdownTimeout)
	defer deadline.Stop()
	for _, e := range entries {
		select {
		case <-e.doneCh:
		case <-deadline.C:
			return
		}
	}
}

func (n *NativeJobs) CloseAll() {
	n.mu.Lock()
	owners := make([]domain.SessionID, 0, len(n.owners))
	for id := range n.owners {
		owners = append(owners, id)
	}
	n.mu.Unlock()
	for _, owner := range owners {
		n.CloseOwner(owner)
	}
}

func (n *NativeJobs) evictLocked(st *ownerState) {
	if len(st.order) <= maxJobsKeptPerOwner {
		return
	}
	kept := make([]string, 0, len(st.order))
	excess := len(st.order) - maxJobsKeptPerOwner
	for _, id := range st.order {
		e := n.jobs[id]
		if excess > 0 && (e == nil || e.snapshot().Terminal()) {
			delete(n.jobs, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	st.order = kept
}
