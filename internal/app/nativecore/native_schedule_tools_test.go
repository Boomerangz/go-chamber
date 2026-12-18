package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeScheduleService struct {
	tasks map[string]app.ScheduledTask
}

func (f *fakeScheduleService) List(context.Context) ([]app.ScheduledTask, error) {
	var out []app.ScheduledTask
	for _, t := range f.tasks {
		out = append(out, t)
	}
	return out, nil
}

func (f *fakeScheduleService) Get(_ context.Context, id string) (app.ScheduledTask, error) {
	t, ok := f.tasks[id]
	if !ok {
		return app.ScheduledTask{}, app.ErrScheduledTaskMissing
	}
	return t, nil
}

func (f *fakeScheduleService) SaveExpected(_ context.Context, id string, expected *int64, input app.ScheduledTaskInput) (app.ScheduledTask, error) {
	if input.Name == "" || input.Prompt == "" {
		return app.ScheduledTask{}, app.ErrInvalidScheduledTask
	}
	if id == "" {
		id = "sched-1"
		t := app.ScheduledTask{ID: id, Revision: 1, NextAt: time.Now().Add(time.Hour), ScheduledTaskInput: input}
		f.tasks[id] = t
		return t, nil
	}
	prev, ok := f.tasks[id]
	if !ok {
		return app.ScheduledTask{}, app.ErrScheduledTaskMissing
	}
	if prev.Loop != nil {
		return app.ScheduledTask{}, app.ErrInvalidScheduledTask
	}
	if expected != nil && prev.Revision != *expected {
		return app.ScheduledTask{}, app.ErrScheduledTaskChanged
	}
	prev.Revision++
	prev.ScheduledTaskInput = input
	f.tasks[id] = prev
	return prev, nil
}

func (f *fakeScheduleService) DeleteExpected(_ context.Context, id string, expected *int64) error {
	prev, ok := f.tasks[id]
	if !ok {
		return app.ErrScheduledTaskMissing
	}
	if prev.Loop != nil {
		return app.ErrInvalidScheduledTask
	}
	if expected != nil && prev.Revision != *expected {
		return app.ErrScheduledTaskChanged
	}
	delete(f.tasks, id)
	return nil
}

func TestScheduleToolsCRUDRevisionConflictAndAuthority(t *testing.T) {
	svc := &fakeScheduleService{
		tasks: map[string]app.ScheduledTask{
			"loop-1": {ID: "loop-1", ScheduledTaskInput: app.ScheduledTaskInput{Name: "Loop", Prompt: "x"}, Loop: &app.ScheduledLoop{Path: ".agents/loops/a.md"}},
		},
	}
	tools := &hookTestTools{}
	createArgs, _ := json.Marshal(map[string]any{
		"name":     "Nightly check",
		"prompt":   "Run tests",
		"schedule": map[string]any{"kind": "daily", "times": []string{"09:00"}, "timezone": "UTC"},
	})
	pauseArgs, _ := json.Marshal(map[string]any{
		"id":               "sched-1",
		"action":           "pause",
		"expectedRevision": 1,
	})
	conflictArgs, _ := json.Marshal(map[string]any{
		"id":               "sched-1",
		"action":           "resume",
		"expectedRevision": 1, // stale, now 2
	})
	loopEditArgs, _ := json.Marshal(map[string]any{
		"id":     "loop-1",
		"action": "pause",
	})
	delArgs, _ := json.Marshal(map[string]any{
		"id":     "sched-1",
		"action": "delete",
	})

	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s0", Name: "schedule_create", Arguments: createArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s1", Name: "schedule_list", Arguments: []byte(`{}`)}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s2", Name: "schedule_view", Arguments: []byte(`{"id":"sched-1"}`)}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s3", Name: "schedule_edit", Arguments: pauseArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s4", Name: "schedule_edit", Arguments: conflictArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s5", Name: "schedule_edit", Arguments: loopEditArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s6", Name: "schedule_edit", Arguments: delArgs}}},
			{Role: "assistant", Text: "done"},
		},
	}

	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"},
		Model: model, Tools: tools, Repo: repo, Cwd: "/workspace",
		PermissionMode: "full-access", Schedules: svc,
	})
	defer func() { _ = r.Close() }()

	if err := r.Send(context.Background(), "t1", "manage schedules"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)

	// Verify conflict and loop errors were reported to model.
	var sawConflict, sawLoopErr, sawDeleted bool
	for _, m := range model.requests[len(model.requests)-1].Messages {
		if m.Role == "tool" {
			if strings.Contains(m.Text, "schedule_conflict") {
				sawConflict = true
			}
			if strings.Contains(m.Text, "Markdown") {
				sawLoopErr = true
			}
			if strings.Contains(m.Text, `"deleted":true`) {
				sawDeleted = true
			}
		}
	}
	if !sawConflict || !sawLoopErr || !sawDeleted {
		t.Fatalf("missing expected tool responses: conflict=%v loop=%v deleted=%v", sawConflict, sawLoopErr, sawDeleted)
	}
	if _, err := svc.Get(context.Background(), "sched-1"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatal("expected sched-1 to be deleted")
	}

	// Scheduled origin cannot create.
	model2 := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "s0", Name: "schedule_create", Arguments: createArgs}}},
			{Role: "assistant", Text: "no"},
		},
	}
	r2 := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s2", Conversation: domain.Conversation{ID: "native2", Model: "test"},
		Model: model2, Tools: tools, Repo: &nativeMemory{}, Cwd: "/workspace",
		PermissionMode: "full-access", Schedules: svc,
	})
	defer func() { _ = r2.Close() }()
	if err := r2.Send(app.WithOrigin(context.Background(), domain.OriginScheduled), "t2", "scheduled"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r2)
	var denied bool
	for _, m := range model2.requests[1].Messages {
		if m.Role == "tool" && strings.Contains(m.Text, "direct human turn") {
			denied = true
		}
	}
	if !denied {
		t.Fatal("expected direct human authority error for scheduled origin")
	}
}
