package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestJobWait(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("owner", JobsOwnerHooks{})
	jobs.RegisterOwner("other", JobsOwnerHooks{})
	start := func(owner domain.SessionID, output string) (domain.Job, chan struct{}) {
		done := make(chan struct{})
		j, err := jobs.StartJob(t.Context(), JobSpec{Owner: owner, Kind: "test", Label: output, Run: func(ctx context.Context, sink *JobSink) JobOutcome {
			sink.Append(output)
			select {
			case <-done:
				return JobOutcome{Status: domain.JobCompleted}
			case <-ctx.Done():
				return JobOutcome{Status: domain.JobFailed}
			}
		}})
		if err != nil {
			t.Fatal(err)
		}
		return j, done
	}
	a, finishA := start("owner", "alpha")
	b, finishB := start("owner", "beta")
	foreign, _ := start("other", "secret")
	rt := NewNativeRuntime(NativeRuntimeConfig{SessionID: "owner", Jobs: jobs})
	defer rt.cancel()
	call := func(ctx context.Context, args string) (string, error) {
		return rt.executeJobTool(ctx, domain.ModelToolCall{Name: "job_wait", Arguments: json.RawMessage(args)})
	}
	for _, args := range []string{`{}`, `{"ids":[],"timeout_ms":10}`, `{"ids":[""],"timeout_ms":10}`, `{"ids":["x"],"timeout_ms":0}`, `{"ids":["x"],"timeout_ms":600001}`, `{"ids":["x"],"timeout_ms":1,"extra":1}`} {
		if _, err := call(t.Context(), args); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	if _, err := call(t.Context(), fmt.Sprintf(`{"ids":[%q,%q],"timeout_ms":10}`, a.ID, foreign.ID)); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("owner fence: %v", err)
	}
	args := fmt.Sprintf(`{"ids":[%q,%q],"timeout_ms":20}`, a.ID, b.ID)
	out, err := call(t.Context(), args)
	if err != nil || !strings.Contains(strings.ToLower(out), "timeout") {
		t.Fatalf("timeout: %q %v", out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = call(ctx, args); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	close(finishB)
	out, err = call(t.Context(), args)
	if err != nil || !strings.Contains(out, b.ID) || !strings.Contains(out, "completed") || !strings.Contains(out, "beta") || strings.Contains(out, "alpha") {
		t.Fatalf("result: %q %v", out, err)
	}
	out, err = call(t.Context(), args)
	if err != nil || !strings.Contains(out, b.ID) || strings.Contains(out, "beta") {
		t.Fatalf("already finished: %q %v", out, err)
	}
	close(finishA)
	out, err = call(t.Context(), fmt.Sprintf(`{"ids":[%q],"timeout_ms":1000}`, a.ID))
	if err != nil || !strings.Contains(out, "alpha") {
		t.Fatalf("other output: %q %v", out, err)
	}
}

func TestJobWaitPreservesOtherNotifications(t *testing.T) {
	for _, mode := range []string{"winner", "timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			jobs := NewNativeJobs()
			defer jobs.CloseAll()
			notices := make(chan string, 4)
			jobs.RegisterOwner("s", JobsOwnerHooks{Deliver: func(text string, done func()) {
				notices <- text
				if done != nil {
					done()
				}
			}})
			start := func() (domain.Job, chan struct{}) {
				finish := make(chan struct{})
				job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "test", Label: "job", Run: func(ctx context.Context, sink *JobSink) JobOutcome {
					select {
					case <-finish:
						sink.Append("output")
						return JobOutcome{Status: domain.JobCompleted}
					case <-ctx.Done():
						return JobOutcome{Status: domain.JobKilled}
					}
				}})
				if err != nil {
					t.Fatal(err)
				}
				return job, finish
			}
			a, finishA := start()
			b, finishB := start()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, _, err := jobs.WaitAny(ctx, "s", []string{a.ID, b.ID}, 50*time.Millisecond, nil)
				result <- err
			}()
			deadline := time.After(time.Second)
			for {
				jobs.mu.Lock()
				entry := jobs.jobs[b.ID]
				entry.mu.Lock()
				registered := len(entry.waitGroups) > 0
				entry.mu.Unlock()
				jobs.mu.Unlock()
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
			switch mode {
			case "winner":
				close(finishA)
			case "cancel":
				cancel()
			}
			err := <-result
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
			if mode != "cancel" && err != nil {
				t.Fatal(err)
			}
			close(finishB)
			select {
			case notice := <-notices:
				if !strings.Contains(notice, b.ID) {
					t.Fatalf("wrong notice: %s", notice)
				}
			case <-time.After(time.Second):
				t.Fatal("other job notification suppressed")
			}
		})
	}
}

func TestJobWaitConcurrentCompletions(t *testing.T) {
	for i := 0; i < 30; i++ {
		jobs := NewNativeJobs()
		notices := make(chan string, 2)
		jobs.RegisterOwner("s", JobsOwnerHooks{Deliver: func(s string, done func()) {
			notices <- s
			if done != nil {
				done()
			}
		}})
		finish := make(chan struct{})
		ids := make([]string, 0, 2)
		for j := 0; j < 2; j++ {
			job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "test", Label: "test", Run: func(ctx context.Context, s *JobSink) JobOutcome {
				select {
				case <-finish:
					return JobOutcome{Status: domain.JobCompleted}
				case <-ctx.Done():
					return JobOutcome{Status: domain.JobKilled}
				}
			}})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, job.ID)
		}
		done := make(chan string, 1)
		go func() { out, _, _ := jobs.WaitAny(t.Context(), "s", ids, time.Second, nil); done <- out }()
		deadline := time.After(time.Second)
		for {
			jobs.mu.Lock()
			e := jobs.jobs[ids[1]]
			e.mu.Lock()
			registered := len(e.waitGroups) > 0
			e.mu.Unlock()
			jobs.mu.Unlock()
			if registered {
				break
			}
			select {
			case <-deadline:
				t.Fatal("registration timeout")
			default:
				time.Sleep(time.Millisecond)
			}
		}
		close(finish)
		out := <-done
		select {
		case notice := <-notices:
			if strings.Contains(out, ids[0]) && !strings.Contains(notice, ids[1]) || strings.Contains(out, ids[1]) && !strings.Contains(notice, ids[0]) {
				t.Fatalf("result %q, notice %q", out, notice)
			}
		case <-time.After(time.Second):
			t.Fatal("other notification suppressed")
		}
		jobs.CloseAll()
	}
}

func TestJobWaitOwnerClosed(t *testing.T) {
	jobs := NewNativeJobs()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	release := make(chan struct{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "test", Label: "test", Run: func(context.Context, *JobSink) JobOutcome { <-release; return JobOutcome{Status: domain.JobCompleted} }})
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, _, err := jobs.WaitAny(t.Context(), "s", []string{job.ID}, time.Second, nil); result <- err }()
	deadline := time.After(time.Second)
	for {
		jobs.mu.Lock()
		e := jobs.jobs[job.ID]
		e.mu.Lock()
		registered := len(e.waitGroups) > 0
		e.mu.Unlock()
		jobs.mu.Unlock()
		if registered {
			break
		}
		select {
		case <-deadline:
			t.Fatal("registration timeout")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	closed := make(chan struct{})
	go func() { jobs.CloseOwner("s"); close(closed) }()
	select {
	case err := <-result:
		if !errors.Is(err, ErrJobNotFound) {
			t.Fatalf("owner closed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait not released on owner close")
	}
	close(release)
	<-closed
}

func TestJobWaitYieldsForSteering(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "test", Label: "test", Run: func(ctx context.Context, _ *JobSink) JobOutcome {
		<-ctx.Done()
		return JobOutcome{Status: domain.JobKilled}
	}})
	if err != nil {
		t.Fatal(err)
	}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Jobs: jobs})
	defer r.cancel()
	r.running, r.acceptingSteer = true, true
	if err := r.Steer(t.Context(), "new guidance"); err != nil {
		t.Fatal(err)
	}
	out, err := r.executeJobTool(t.Context(), domain.ModelToolCall{Name: "job_wait", Arguments: []byte(fmt.Sprintf(`{"ids":[%q],"timeout_ms":1000}`, job.ID))})
	if err != nil || !strings.Contains(out, "queued message") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	out, err = r.executeJobTool(t.Context(), domain.ModelToolCall{Name: "job_wait", Arguments: []byte(fmt.Sprintf(`{"ids":[%q],"timeout_ms":10}`, job.ID))})
	if err != nil || !strings.Contains(out, "queued message") {
		t.Fatalf("second wait: out=%q err=%v", out, err)
	}
	if list := jobs.List("s"); len(list) != 1 || list[0].Terminal() {
		t.Fatalf("job stopped on yield: %+v", list)
	}
}

func TestDrainedSteeringDoesNotInterruptLaterJobWait(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "test", Label: "test", Run: func(ctx context.Context, _ *JobSink) JobOutcome {
		<-ctx.Done()
		return JobOutcome{Status: domain.JobKilled}
	}})
	if err != nil {
		t.Fatal(err)
	}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Jobs: jobs})
	defer r.cancel()
	r.running, r.acceptingSteer = true, true
	if err := r.Steer(t.Context(), "guidance"); err != nil {
		t.Fatal(err)
	}
	r.drainSteering("turn")
	out, err := r.executeJobTool(t.Context(), domain.ModelToolCall{Name: "job_wait", Arguments: []byte(fmt.Sprintf(`{"ids":[%q],"timeout_ms":10}`, job.ID))})
	if err != nil || !strings.Contains(out, "timeout") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
