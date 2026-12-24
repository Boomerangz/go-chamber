package nativecore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestChildWaitRenewsStepBudgetAfterActualWait(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	gate := make(chan struct{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "test", Run: func(ctx context.Context, _ *JobSink) JobOutcome {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return JobOutcome{}
	}})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	model := nativeModelFunc(func(ctx context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		calls++
		switch calls {
		case 1:
			return domain.ModelResult{Message: domain.ModelMessage{ToolCalls: []domain.ModelToolCall{{ID: "wait", Name: "job_wait", Arguments: []byte(fmt.Sprintf(`{"ids":[%q],"timeout_ms":1100}`, job.ID))}}}}, nil
		case 2:
			return domain.ModelResult{Message: domain.ModelMessage{Text: "still waiting"}}, nil
		default:
			close(gate)
			_, _, err := jobs.Output(ctx, "s", job.ID, true, time.Second, nil)
			return domain.ModelResult{Message: domain.ModelMessage{Text: "done"}}, err
		}
	})
	r, _ := hookRuntime(t, model, &hookTestTools{}, nil, extensions.ToolPolicy{}, nil)
	r.cfg.Conversation.Parent = "parent"
	r.cfg.Conversation.StepLimit = 2
	r.cfg.Jobs = jobs
	if err := r.Send(t.Context(), "turn", "do work"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if result := events[len(events)-1].Result; result == nil || result.IsError || result.Text != "done" {
		t.Fatalf("calls=%d result=%+v", calls, result)
	}
}

func TestChildTurnContinuesWithUnfinishedJobsReminder(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	gate := make(chan struct{})
	job, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "long task", Run: func(ctx context.Context, _ *JobSink) JobOutcome {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return JobOutcome{}
	}})
	if err != nil {
		t.Fatal(err)
	}
	var reminder string
	calls := 0
	model := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		calls++
		if calls == 1 {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "waiting"}}, nil
		}
		reminder = req.Messages[len(req.Messages)-1].Text
		close(gate)
		_, _, err := jobs.Output(ctx, "s", job.ID, true, time.Second, nil)
		if err != nil {
			return domain.ModelResult{}, err
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "finished"}}, nil
	})
	r, _ := hookRuntime(t, model, &hookTestTools{}, nil, extensions.ToolPolicy{}, nil)
	r.cfg.Conversation.Parent = "parent"
	r.cfg.Jobs = jobs
	if err := r.Send(t.Context(), "turn", "do work"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if calls != 2 || !strings.Contains(reminder, job.ID) || !strings.Contains(reminder, "job_wait") || !strings.Contains(reminder, "running") {
		t.Fatalf("calls=%d reminder=%q", calls, reminder)
	}
	if result := events[len(events)-1].Result; result == nil || result.Text != "finished" || result.IsError {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestUnfinishedWorkReminderIncludesOtherBackgroundWork(t *testing.T) {
	r := NewNativeRuntime(NativeRuntimeConfig{})
	defer r.cancel()
	finish := r.TrackBackgroundTask()
	reminder := r.unfinishedWorkReminder()
	if !strings.Contains(reminder, "list_agents") || !strings.Contains(reminder, "wait_agent") {
		t.Fatalf("missing child agent guidance: %q", reminder)
	}
	finish()
	if reminder := r.unfinishedWorkReminder(); reminder != "" {
		t.Fatalf("unexpected reminder: %q", reminder)
	}
}

func TestUnfinishedWorkReminderNamesBackgroundAgents(t *testing.T) {
	r := NewNativeRuntime(NativeRuntimeConfig{})
	defer r.cancel()
	finish := r.TrackBackgroundAgent("child-42")
	reminder := r.unfinishedWorkReminder()
	if !strings.Contains(reminder, "child-42") || !strings.Contains(reminder, "running for") || !strings.Contains(reminder, "wait_agent") {
		t.Fatalf("missing child identity or elapsed time: %q", reminder)
	}
	finish()
	finish()
	if reminder := r.unfinishedWorkReminder(); reminder != "" {
		t.Fatalf("unexpected reminder: %q", reminder)
	}
}

func TestRootTurnDoesNotWaitForBackgroundJobs(t *testing.T) {
	jobs := NewNativeJobs()
	defer jobs.CloseAll()
	jobs.RegisterOwner("s", JobsOwnerHooks{})
	_, err := jobs.StartJob(t.Context(), JobSpec{Owner: "s", Kind: "bash", Label: "test", Run: func(ctx context.Context, _ *JobSink) JobOutcome {
		<-ctx.Done()
		return JobOutcome{}
	}})
	if err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{steps: []domain.ModelMessage{{Text: "waiting"}}}
	r, _ := hookRuntime(t, model, &hookTestTools{}, nil, extensions.ToolPolicy{}, nil)
	r.cfg.Jobs = jobs
	if err := r.Send(t.Context(), "turn", "do work"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	if len(model.requests) != 1 {
		t.Fatalf("root continued unexpectedly: %d requests", len(model.requests))
	}
}
