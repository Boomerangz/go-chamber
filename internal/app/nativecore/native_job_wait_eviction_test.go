package nativecore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestWaitAnyReturnsWinnerEvictedBeforeOutput(t *testing.T) {
	jobs := NewNativeJobs()
	jobs.RegisterOwner("owner", JobsOwnerHooks{})
	defer jobs.CloseAll()
	finish := make(chan struct{})
	winner, err := jobs.StartJob(t.Context(), JobSpec{Owner: "owner", Kind: "test", Label: "winner", Run: func(ctx context.Context, sink *JobSink) JobOutcome {
		select {
		case <-finish:
			sink.Append("winner output")
			return JobOutcome{Status: domain.JobCompleted}
		case <-ctx.Done():
			return JobOutcome{Status: domain.JobKilled}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	jobs.mu.Lock()
	entry := jobs.jobs[winner.ID]
	jobs.mu.Unlock()
	for i := 0; i < maxJobsKeptPerOwner-1; i++ {
		job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "owner", Kind: "test", Label: "filler", Run: func(context.Context, *JobSink) JobOutcome { return JobOutcome{Status: domain.JobCompleted} }})
		if err != nil {
			t.Fatal(err)
		}
		jobs.mu.Lock()
		done := jobs.jobs[job.ID].doneCh
		jobs.mu.Unlock()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("filler did not finish")
		}
	}
	type result struct {
		out string
		ok  bool
		err error
	}
	resultCh := make(chan result, 1)
	go func() {
		out, ok, err := jobs.WaitAny(t.Context(), "owner", []string{winner.ID}, 5*time.Second, nil)
		resultCh <- result{out, ok, err}
	}()
	deadline := time.After(time.Second)
	for {
		entry.mu.Lock()
		registered := len(entry.waitGroups) != 0
		entry.mu.Unlock()
		if registered {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not register")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	jobs.mu.Lock()
	close(finish)
	select {
	case <-entry.doneCh:
	case <-time.After(time.Second):
		jobs.mu.Unlock()
		t.Fatal("winner did not finish")
	}
	// Simulate the next insertion under the same lock used by StartJob.
	extra := &jobEntry{owner: "owner", job: domain.Job{ID: "extra", Status: domain.JobRunning}, sink: newJobSink(), doneCh: make(chan struct{}), cancel: func() {}}
	jobs.jobs[extra.job.ID] = extra
	st := jobs.owners["owner"]
	st.order = append(st.order, extra.job.ID)
	jobs.evictLocked(st)
	_, retained := jobs.jobs[winner.ID]
	delete(jobs.jobs, extra.job.ID)
	st.order = st.order[:len(st.order)-1]
	jobs.mu.Unlock()
	if retained {
		t.Fatal("winner was not evicted")
	}
	select {
	case got := <-resultCh:
		if got.err != nil || !got.ok || !strings.Contains(got.out, winner.ID) || !strings.Contains(got.out, "winner output") || !strings.Contains(got.out, "[status: completed]") {
			t.Fatalf("WaitAny = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not return")
	}
}
