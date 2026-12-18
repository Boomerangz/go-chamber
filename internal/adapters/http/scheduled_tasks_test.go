package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestScheduledTaskHTTPRejectsInvalidSchedulesAndKeepsTheNextRun(t *testing.T) {
	store := projectTestStore(t)
	now := time.Date(2026, 12, 4, 8, 30, 0, 0, time.UTC)
	var launches int
	service := scheduler.NewScheduledTasks(store.ScheduledTasks(), func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		launches++
		return "", errors.New("provider unavailable")
	}, nil, func() time.Time { return now })
	handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, ScheduledTasks: service})
	const path = "/api/scheduled-tasks"
	for _, input := range []string{
		`{`,
		`{"name":"","prompt":"Review outputs","schedule":{"kind":"daily","timezone":"UTC","times":["09:00"]}}`,
		`{"name":"Review","prompt":"Review outputs","cwd":"relative","schedule":{"kind":"daily","timezone":"UTC","times":["09:00"]}}`,
		`{"name":"Review","prompt":"Review outputs","cleanupWorktree":true,"schedule":{"kind":"daily","timezone":"UTC","times":["09:00"]}}`,
		`{"name":"Review","prompt":"Review outputs","runInWorktree":true,"schedule":{"kind":"daily","timezone":"UTC","times":["09:00"]}}`,
		`{"name":"Review","prompt":"Review outputs","enabled":true,"schedule":{"kind":"once","at":"2026-12-04T06:00:00Z"}}`,
	} {
		requestJSONForTest(t, handler, http.MethodPost, path, input, http.StatusBadRequest, nil)
	}
	requestJSONForTest(t, handler, http.MethodPost, path+"/cron-preview", `{"cron":"invalid","timezone":"UTC"}`, http.StatusBadRequest, nil)
	var preview []time.Time
	requestJSONForTest(t, handler, http.MethodPost, path+"/cron-preview", `{"cron":"0 9 * * *","timezone":"UTC"}`, http.StatusOK, &preview)
	if len(preview) != 4 || !preview[0].Equal(now.Add(30*time.Minute)) || !preview[3].Equal(preview[0].Add(72*time.Hour)) {
		t.Fatalf("unexpected preview %v", preview)
	}
	var task app.ScheduledTask
	requestJSONForTest(t, handler, http.MethodPost, path, `{"name":"Review","prompt":"Review outputs","enabled":true,"schedule":{"kind":"daily","timezone":"UTC","times":["09:00"]}}`, http.StatusOK, &task)
	if !task.NextAt.Equal(preview[0]) || launches != 0 {
		t.Fatalf("creating or previewing a schedule launched work: %+v, launches %d", task, launches)
	}
	var run app.ScheduledRun
	requestJSONForTest(t, handler, http.MethodPost, path+"/"+task.ID+"/run", "", http.StatusOK, &run)
	if launches != 1 || run.Status != "failed" || !strings.Contains(run.Error, "provider unavailable") {
		t.Fatalf("failed launch %+v, launches %d", run, launches)
	}
	var list []app.ScheduledTask
	requestJSONForTest(t, handler, http.MethodGet, path, "", http.StatusOK, &list)
	if len(list) != 1 || !list[0].NextAt.Equal(task.NextAt) {
		t.Fatalf("manual dispatch changed the recurring schedule: %+v", list)
	}
	var history []app.ScheduledRun
	requestJSONForTest(t, handler, http.MethodGet, path+"/"+task.ID+"/runs", "", http.StatusOK, &history)
	if len(history) != 1 || history[0].ID != run.ID || history[0].Status != run.Status {
		t.Fatalf("unexpected run history %+v", history)
	}
	requestJSONForTest(t, handler, http.MethodDelete, path+"/"+task.ID, "", http.StatusNoContent, nil)
	requestJSONForTest(t, handler, http.MethodPost, path+"/"+task.ID+"/run", "", http.StatusNotFound, nil)
}

func TestScheduledLoopHTTPRequiresFreshApprovalAfterAnEdit(t *testing.T) {
	store := projectTestStore(t)
	root := t.TempDir()
	dir := filepath.Join(root, ".agents", "loops")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const markdown = "---\nname: Review\nschedule: '0 9 * * *'\nmodel: test/native\ntimezone: UTC\nenabled: true\n---\nCheck the reports.\n"
	file := filepath.Join(dir, "review.md")
	if err := os.WriteFile(file, []byte(markdown), 0o600); err != nil {
		t.Fatal(err)
	}
	var prompt string
	service := scheduler.NewScheduledTasks(store.ScheduledTasks(), func(_ context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		prompt = task.Prompt
		return "scheduled", nil
	}, nil, time.Now).WithLoopFiles(fsys.ScheduledLoops{})
	handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, ScheduledTasks: service})
	const path = "/api/scheduled-tasks"
	encode := func(value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	var tasks []app.ScheduledTask
	requestJSONForTest(t, handler, http.MethodPost, path+"/sync-loops", encode(map[string]string{"cwd": root}), http.StatusOK, &tasks)
	if len(tasks) != 1 || tasks[0].Loop == nil || tasks[0].Enabled {
		t.Fatalf("an imported project loop should await approval: %+v", tasks)
	}
	task := path + "/" + tasks[0].ID
	var original, edited scheduler.LoopDocument
	requestJSONForTest(t, handler, http.MethodGet, task+"/loop", "", http.StatusOK, &original)
	requestJSONForTest(t, handler, http.MethodPut, task+"/loop/enabled", encode(map[string]string{"version": original.Version}), http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPut, task+"/loop", encode(scheduler.LoopDocument{Version: original.Version, Markdown: markdown + "Review the latest report.\n"}), http.StatusNoContent, nil)
	requestJSONForTest(t, handler, http.MethodPost, task+"/run?loopVersion="+original.Version, "", http.StatusConflict, nil)
	if prompt != "" {
		t.Fatal("a stale approval launched the edited loop")
	}
	requestJSONForTest(t, handler, http.MethodGet, task+"/loop", "", http.StatusOK, &edited)
	requestJSONForTest(t, handler, http.MethodPut, task+"/loop/enabled", encode(map[string]any{"version": edited.Version, "enabled": true}), http.StatusNoContent, nil)
	var run app.ScheduledRun
	requestJSONForTest(t, handler, http.MethodPost, task+"/run?loopVersion="+edited.Version, "", http.StatusOK, &run)
	if run.SessionID != "scheduled" || !strings.Contains(prompt, "Review the latest report.") {
		t.Fatalf("approved edited run: %+v, prompt %q", run, prompt)
	}
	requestJSONForTest(t, handler, http.MethodDelete, task+"/loop?version="+edited.Version, "", http.StatusNoContent, nil)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("confirmed deletion left the loop file: %v", err)
	}
}
