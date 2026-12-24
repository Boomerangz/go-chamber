package nativecore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestJobReminder(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	notices := make(chan string, 10)
	jobs.RegisterOwner("s", JobsOwnerHooks{Deliver: func(s string, done func()) {
		notices <- s
		if done != nil {
			done()
		}
	}})
	finish := make(chan struct{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "test", ReminderAfter: 20 * time.Millisecond, Run: func(ctx context.Context, sink *JobSink) JobOutcome {
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return JobOutcome{}
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-notices:
		if !strings.Contains(msg, job.ID) || !strings.Contains(msg, "running") {
			t.Fatal(msg)
		}
	case <-time.After(time.Second):
		t.Fatal("missing reminder")
	}
	select {
	case msg := <-notices:
		t.Fatalf("duplicate: %s", msg)
	case <-time.After(40 * time.Millisecond):
	}
	rt := NewNativeRuntime(NativeRuntimeConfig{Jobs: jobs, SessionID: "s"})
	defer rt.cancel()
	_, err = rt.executeJobTool(t.Context(), domain.ModelToolCall{Name: "job_notify", Arguments: json.RawMessage(fmt.Sprintf(`{"id":%q,"after_ms":100}`, job.ID))})
	if err != nil {
		t.Fatal(err)
	}
	close(finish)
	select {
	case <-notices:
	case <-time.After(time.Second):
		t.Fatal("missing completion")
	}
	select {
	case msg := <-notices:
		t.Fatalf("reminder after completion: %s", msg)
	case <-time.After(150 * time.Millisecond):
	}
	if _, err = jobs.Notify("other", job.ID, time.Millisecond); err == nil {
		t.Fatal("owner fence")
	}
	if _, err = jobs.Notify("s", job.ID, time.Millisecond); err == nil {
		t.Fatal("terminal job")
	}
}

func TestReminderReplacementAndValidation(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	notices := make(chan string, 10)
	jobs.RegisterOwner("s", JobsOwnerHooks{Deliver: func(s string, done func()) { notices <- s }})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "test", Run: func(ctx context.Context, _ *JobSink) JobOutcome { <-ctx.Done(); return JobOutcome{} }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = jobs.Notify("s", job.ID, 0); err == nil {
		t.Fatal("zero delay accepted")
	}
	if _, err = jobs.Notify("s", job.ID, 25*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err = jobs.Notify("s", job.ID, 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-notices:
		t.Fatalf("replaced reminder fired: %s", msg)
	case <-time.After(70 * time.Millisecond):
	}
	select {
	case <-notices:
	case <-time.After(time.Second):
		t.Fatal("replacement did not fire")
	}
}
