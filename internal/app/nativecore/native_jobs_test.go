package nativecore

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestQueuedJobResultsAreSilentAndBatched(t *testing.T) {
	r := NewNativeRuntime(NativeRuntimeConfig{})
	defer r.cancel()
	r.running, r.acceptingSteer = true, true
	for _, result := range []string{"first", "second"} {
		if err := r.SteerBackgroundResult(t.Context(), result); err != nil {
			t.Fatal(err)
		}
	}
	r.drainSteering("turn")
	msgs := r.cfg.Conversation.Messages
	if len(msgs) != 1 || msgs[0].Text != "first\nsecond" || r.turnDirectHuman || len(r.Events()) != 0 {
		t.Fatalf("unexpected job steering: %+v, events=%d", msgs, len(r.Events()))
	}
}

func TestJobResultConsumesOnlyInlineOutput(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	delivered := make(chan string, 1)
	jobs.RegisterOwner("s", JobsOwnerHooks{Deliver: func(text string, done func()) { delivered <- text }})
	for _, output := range []string{"failed here", strings.Repeat("x", maxJobInlineNotice+1)} {
		job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "long command", Run: func(_ context.Context, sink *JobSink) JobOutcome {
			sink.Append(output)
			code := 1
			return JobOutcome{Status: domain.JobFailed, ExitCode: &code}
		}})
		if err != nil {
			t.Fatal(err)
		}
		msg := <-delivered
		if !strings.HasPrefix(msg, `<job id="`+job.ID+`" status="failed" exitCode=1>`) || strings.Contains(msg, "long command") {
			t.Errorf("unexpected notice: %s", msg)
		}
		out, terminal, err := jobs.Output(t.Context(), "s", job.ID, false, 0, nil)
		inline := len(output) <= maxJobInlineNotice
		if err != nil || !terminal || strings.Contains(msg, output) != inline || strings.Contains(out, output) == inline || strings.Contains(msg, "job_output") == inline {
			t.Fatalf("inline=%v: notice=%q, output=%q err=%v", inline, msg, out, err)
		}
	}
}

func TestNativeJobsLifecycleOwnerFenceAndLimits(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()

	var mu sync.Mutex
	var published [][]domain.Job
	var delivered []string
	bgCount := 0

	jobs.RegisterOwner("s1", JobsOwnerHooks{
		Publish: func(list []domain.Job) {
			mu.Lock()
			published = append(published, list)
			mu.Unlock()
		},
		TrackBackground: func() func() {
			mu.Lock()
			bgCount++
			mu.Unlock()
			return func() {
				mu.Lock()
				bgCount--
				mu.Unlock()
			}
		},
		Deliver: func(text string, done func()) {
			mu.Lock()
			delivered = append(delivered, text)
			mu.Unlock()
			if done != nil {
				done()
			}
		},
	})

	gate := make(chan struct{})
	j, err := jobs.StartJob(context.Background(), JobSpec{
		Owner: "s1",
		Kind:  "bash",
		Label: "echo hi",
		Run: func(ctx context.Context, sink *JobSink) JobOutcome {
			sink.Append("hello ")
			<-gate
			sink.Append("world\n")
			code := 0
			return JobOutcome{Status: domain.JobCompleted, ExitCode: &code}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(j.ID, "bash-") || j.Status != domain.JobRunning {
		t.Fatalf("unexpected job: %+v", j)
	}

	// Owner fence: another session cannot read or kill.
	if _, _, err := jobs.Output(context.Background(), "other", j.ID, false, 0, nil); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expected ErrJobNotFound for other owner, got %v", err)
	}
	if _, err := jobs.Kill("other", j.ID, "nope", false); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expected ErrJobNotFound on Kill for other owner, got %v", err)
	}

	// Wait with timeout while still running.
	out, terminal, err := jobs.Output(context.Background(), "s1", j.ID, true, 15*time.Millisecond, nil)
	if err != nil || terminal || !strings.Contains(out, "hello ") || !strings.Contains(out, "[status: running]") {
		t.Fatalf("unexpected partial output: out=%q terminal=%v err=%v", out, terminal, err)
	}

	// Finish job and wait for completion.
	close(gate)
	out2, terminal2, err := jobs.Output(context.Background(), "s1", j.ID, true, time.Second, nil)
	if err != nil || !terminal2 || !strings.Contains(out2, "world") {
		t.Fatalf("unexpected final output: out=%q terminal=%v err=%v", out2, terminal2, err)
	}

	// Subsequent read returns (no new output).
	out3, terminal3, err := jobs.Output(context.Background(), "s1", j.ID, false, 0, nil)
	if err != nil || !terminal3 || !strings.Contains(out3, "(no new output)") {
		t.Fatalf("unexpected subsequent output: out=%q terminal=%v err=%v", out3, terminal3, err)
	}

	// Wait briefly for background tracker & delivery.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		c := bgCount
		mu.Unlock()
		if c == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if bgCount != 0 {
		t.Fatalf("background count leaked: %d", bgCount)
	}
	if len(delivered) != 0 {
		t.Fatalf("expected collected job to suppress duplicate delivery, got %v", delivered)
	}
	if len(published) < 2 {
		t.Fatalf("expected publish calls, got %d", len(published))
	}
}

func TestNativeJobsMaxActiveLimitAndKill(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s1", JobsOwnerHooks{})

	for i := range maxActiveJobsPerOwner {
		_, err := jobs.StartJob(context.Background(), JobSpec{
			Owner: "s1",
			Kind:  "bash",
			Label: "sleep",
			Run: func(ctx context.Context, _ *JobSink) JobOutcome {
				<-ctx.Done()
				return JobOutcome{Status: domain.JobKilled, Detail: "cancelled"}
			},
		})
		if err != nil {
			t.Fatalf("job %d failed: %v", i, err)
		}
	}
	if _, err := jobs.StartJob(context.Background(), JobSpec{
		Owner: "s1", Kind: "bash", Label: "overflow",
		Run: func(context.Context, *JobSink) JobOutcome { return JobOutcome{Status: domain.JobCompleted} },
	}); err == nil {
		t.Fatal("expected active jobs limit error")
	}
}
