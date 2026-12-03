package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var errLoopSource = fmt.Errorf("%w: use the loop's Markdown file", ErrInvalidScheduledTask)

type ScheduledLoop struct {
	Path        string `json:"path"`
	Project     bool   `json:"project"`
	FileEnabled bool   `json:"fileEnabled"`
	Version     string `json:"version"`
	Issue       string `json:"issue,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Approved    string `json:"approved,omitempty"`
	Shadowed    bool   `json:"shadowed,omitempty"`
}

type LoopDocument struct {
	Markdown string `json:"markdown"`
	Version  string `json:"version"`
}

type LoopFile struct {
	LoopDocument
	Path    string
	Project bool
}

type LoopDefinition struct {
	Name, Prompt, Schedule, Timezone, Agent, Model string
	Enabled                                        bool
}

type LoopFiles interface {
	// Scan returns the resolved working directory and files in precedence order.
	Scan(context.Context, string) (string, []LoopFile, error)
	Read(path string) (LoopDocument, error)
	Parse(markdown string) (LoopDefinition, error)
	Write(path, version, markdown string) error
	SetEnabled(path, version string, enabled bool) error
	Remove(path, version string) error
}

func (s *ScheduledTasks) WithLoopFiles(files LoopFiles) *ScheduledTasks {
	s.loops = files
	return s
}

func visibleScheduledTasks(tasks []ScheduledTask) []ScheduledTask {
	return slices.DeleteFunc(tasks, func(task ScheduledTask) bool { return task.Loop != nil && task.Loop.Shadowed })
}

func (s *ScheduledTasks) SyncLoops(ctx context.Context, cwd string) ([]ScheduledTask, error) {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	if err := s.syncLoops(ctx, strings.TrimSpace(cwd), loopApproval{}); err != nil {
		return nil, err
	}
	return s.List(ctx)
}

func (s *ScheduledTasks) LoopDocument(ctx context.Context, id string) (LoopDocument, error) {
	task, err := s.loopTask(ctx, id)
	if err != nil {
		return LoopDocument{}, err
	}
	return s.loops.Read(task.Loop.Path)
}

func (s *ScheduledTasks) SaveLoopDocument(ctx context.Context, id, version, markdown string) error {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	task, err := s.loopTask(ctx, id)
	if err != nil {
		return err
	}
	if _, _, err := s.parseLoop(task.Cwd, task.Loop.Path, markdown); err != nil {
		return err
	}
	if err := s.loops.Write(task.Loop.Path, version, markdown); err != nil {
		return err
	}
	return s.syncLoops(ctx, task.Cwd, loopApproval{})
}

func (s *ScheduledTasks) SetLoopEnabled(ctx context.Context, id, version string, enabled bool) error {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	task, err := s.loopTask(ctx, id)
	if err != nil {
		return err
	}
	if err := s.syncLoops(ctx, task.Cwd, loopApproval{}); err != nil {
		return err
	}
	task, err = s.loopTask(ctx, id)
	if err != nil {
		return err
	}
	if task.Loop.Version != version || task.Loop.Issue != "" {
		return ErrScheduledTaskChanged
	}
	if err := s.loops.SetEnabled(task.Loop.Path, version, enabled); err != nil {
		return err
	}
	approval := loopApproval{path: task.Loop.Path}
	if enabled {
		approval.fingerprint = task.Loop.Fingerprint
	}
	return s.syncLoops(ctx, task.Cwd, approval)
}

func (s *ScheduledTasks) DeleteLoop(ctx context.Context, id, version string) error {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	task, err := s.loopTask(ctx, id)
	if err != nil {
		return err
	}
	if err := s.loops.Remove(task.Loop.Path, version); err != nil {
		return err
	}
	return s.syncLoops(ctx, task.Cwd, loopApproval{})
}

func (s *ScheduledTasks) loopTask(ctx context.Context, id string) (ScheduledTask, error) {
	task, err := s.repo.GetScheduledTask(ctx, id)
	if err != nil {
		return task, err
	}
	if s.loops == nil || task.Loop == nil || task.Loop.Shadowed {
		return ScheduledTask{}, ErrScheduledTaskMissing
	}
	return task, nil
}

type loopApproval struct{ path, fingerprint string }

func (s *ScheduledTasks) syncLoops(ctx context.Context, cwd string, approval loopApproval) error {
	if s.loops == nil {
		return ErrScheduledTaskMissing
	}
	cwd, files, err := s.loops.Scan(ctx, cwd)
	if err != nil {
		return err
	}
	tasks, err := s.repo.ListScheduledTasks(ctx)
	if err != nil {
		return err
	}
	previous := make(map[string]ScheduledTask)
	for _, task := range tasks {
		if task.Loop != nil && task.Cwd == cwd {
			previous[task.Loop.Path] = task
		}
	}
	claimedNames := make(map[string]bool)
	var saves []ScheduledTask
	for _, file := range files {
		old := previous[file.Path]
		delete(previous, file.Path)
		task := s.loopFromFile(cwd, file, old, approval)
		if task.Loop == nil {
			continue
		}
		task.Loop.Shadowed = claimedNames[task.Name]
		claimedNames[task.Name] = true
		task.Enabled = !task.Loop.Shadowed && task.Loop.FileEnabled && (!task.Loop.Project || task.Loop.Approved == task.Loop.Fingerprint)
		if !task.Enabled {
			task.NextAt = time.Time{}
		} else if task.NextAt.IsZero() {
			task.NextAt, err = task.nextOccurrence(s.now())
			if err != nil {
				return err
			}
		}
		if old.Loop != nil && *old.Loop == *task.Loop && old.Name == task.Name && old.Enabled == task.Enabled && old.ScheduleVersion == task.ScheduleVersion {
			continue
		}
		saves = append(saves, task)
	}
	if len(saves) == 0 && len(previous) == 0 {
		return nil
	}
	removals := make([]ScheduledTask, 0, len(previous))
	for _, task := range previous {
		removals = append(removals, task)
	}
	if err := s.repo.ApplyLoopChanges(ctx, saves, removals); err != nil {
		return err
	}
	s.notifyScheduleChange()
	return nil
}

func (s *ScheduledTasks) loopFromFile(cwd string, file LoopFile, old ScheduledTask, approval loopApproval) ScheduledTask {
	task, next, err := s.parseLoop(cwd, file.Path, file.Markdown)
	loop := ScheduledLoop{Path: file.Path, Project: file.Project, Version: file.Version}
	if err != nil {
		if old.Loop == nil {
			return ScheduledTask{}
		}
		loop = *old.Loop
		loop.Version, loop.Issue = file.Version, err.Error()
		old.Loop = &loop
		return old
	}
	task.ID, task.Revision = old.ID, old.Revision
	if task.ID == "" {
		task.ID = randomID()
	}
	loop.FileEnabled, task.Enabled = task.Enabled, false
	loop.Fingerprint = loopFingerprint(task)
	if old.Loop != nil && old.Loop.Fingerprint == loop.Fingerprint {
		loop.Approved = old.Loop.Approved
		if old.Enabled && !old.NextAt.IsZero() && old.ScheduleVersion == task.ScheduleVersion {
			next = old.NextAt
		}
	}
	if approval.path == loop.Path && (approval.fingerprint == "" || approval.fingerprint == loop.Fingerprint) {
		loop.Approved = approval.fingerprint
	}
	task.Loop, task.NextAt = &loop, next
	return task
}

func (s *ScheduledTasks) parseLoop(cwd, path, markdown string) (ScheduledTask, time.Time, error) {
	def, err := s.loops.Parse(markdown)
	if err != nil {
		return ScheduledTask{}, time.Time{}, err
	}
	input := ScheduledTaskInput{Name: strings.TrimSpace(def.Name), Prompt: strings.TrimSpace(def.Prompt), Cwd: cwd, Enabled: def.Enabled,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: strings.TrimSpace(def.Schedule), Timezone: strings.TrimSpace(def.Timezone)}}
	var mode string
	switch def.Agent {
	case "", "build":
		input.Agent = domain.AgentNative
	case "plan":
		input.Agent, mode = domain.AgentNative, "read-only"
	default:
		input.Agent = domain.AgentKind(def.Agent)
	}
	input.Model = strings.TrimSpace(def.Model)
	provider, model, qualified := strings.Cut(input.Model, "/")
	if existingProvider, existingModel, explicit := strings.Cut(input.Model, ":"); input.Agent == domain.AgentNative && explicit && (existingProvider == "codex" || existingProvider == "openrouter") && existingModel != "" {
		// Native's provider:model format is already qualified.
	} else if !qualified || provider == "" || model == "" {
		return ScheduledTask{}, time.Time{}, fmt.Errorf("%w: loop model needs a provider and model", ErrInvalidScheduledTask)
	} else if input.Agent == domain.AgentNative {
		if provider == "codex" || provider == "openrouter" {
			input.Model = provider + ":" + model
		} else {
			input.Model = "openrouter:" + input.Model
		}
	}
	if err := input.validate(); err != nil {
		return ScheduledTask{}, time.Time{}, err
	}
	task := ScheduledTask{ScheduledTaskInput: input, PermissionMode: mode, Loop: &ScheduledLoop{Path: path}, ScheduleVersion: cronScheduleVersion}
	next, err := task.nextOccurrence(s.now())
	return task, next, err
}

func loopFingerprint(task ScheduledTask) string {
	input := task.ScheduledTaskInput
	input.Name, input.Enabled = "", false
	body, _ := json.Marshal(input) // Input contains only JSON primitives and time.Time.
	return fmt.Sprintf("%x", sha256.Sum256(append(body, task.PermissionMode...)))
}

func (s *ScheduledTasks) refreshLoopForManualRun(ctx context.Context, before ScheduledTask) (ScheduledTask, error) {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	if err := s.syncLoops(ctx, before.Cwd, loopApproval{}); err != nil {
		return ScheduledTask{}, err
	}
	after, err := s.loopTask(ctx, before.ID)
	if err == nil && (after.Loop.Version != before.Loop.Version || after.Loop.Fingerprint != before.Loop.Fingerprint) {
		err = ErrScheduledTaskChanged
	}
	return after, err
}

func (s *ScheduledTasks) refreshDueLoops(ctx context.Context, tasks []ScheduledTask) ([]ScheduledTask, map[string]bool, error) {
	due := make(map[string]bool)
	now := s.now()
	for _, task := range tasks {
		if task.Loop != nil && task.Enabled && !task.NextAt.IsZero() && !task.NextAt.After(now) {
			due[task.Cwd] = false
		}
	}
	if len(due) == 0 {
		return tasks, nil, nil
	}
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	var err error
	for cwd := range due {
		if syncErr := s.syncLoops(ctx, cwd, loopApproval{}); syncErr != nil {
			due[cwd] = true
			err = errors.Join(err, syncErr)
		}
	}
	latest, listErr := s.repo.ListScheduledTasks(ctx)
	return latest, due, errors.Join(err, listErr)
}
