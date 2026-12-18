package multirun

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type MultiRunSourceInput struct {
	Choices []MultiRunChoice `json:"choices"`
	Isolate bool             `json:"isolate"`
	Branch  string           `json:"branch"`
}

type MultiRunComparisonSource struct {
	GroupID    string `json:"groupId"`
	ImageCount int    `json:"imageCount,omitempty"`
}

// ComparisonSource returns the active comparison for a session, or verifies
// that its original prompt can seed a new comparison.
func (s *MultiRuns) ComparisonSource(ctx context.Context, id domain.SessionID) (MultiRunComparisonSource, error) {
	groupID, err := s.repo.ActiveMultiRunForSession(ctx, id)
	if err != nil || groupID != "" {
		return MultiRunComparisonSource{GroupID: groupID}, err
	}
	_, prompt, err := s.firstRunPrompt(ctx, id)
	return MultiRunComparisonSource{ImageCount: len(prompt.Images)}, err
}

func (s *MultiRuns) AskAnotherModel(ctx context.Context, id domain.SessionID, in MultiRunSourceInput) (MultiRun, error) {
	groupID, err := s.repo.ActiveMultiRunForSession(ctx, id)
	if err != nil {
		return MultiRun{}, err
	}
	if groupID != "" {
		return s.repo.GetMultiRun(ctx, groupID)
	}
	source, prompt, err := s.firstRunPrompt(ctx, id)
	if err != nil {
		return MultiRun{}, err
	}
	if len(in.Choices) >= maxRunsPerVariant {
		return MultiRun{}, fmt.Errorf("%w: select up to four additional runs", ErrInvalidMultiRun)
	}
	name := strings.Join(strings.Fields(source.Title), " ")
	if name == "" {
		name = strings.Join(strings.Fields(prompt.Text), " ")
	}
	if name == "" {
		name = "app.Image prompt"
	}
	model := source.Model
	if model == "" {
		model = "Default"
	}
	group := MultiRun{
		ID: app.RandomID(), Name: multiRunText(name, 117), Cwd: source.Cwd, CreatedAt: time.Now().UTC(),
		Runs: []MultiRunEntry{{SessionID: id, Model: model, Effort: source.Effort, Status: "launched"}},
	}
	if len(prompt.Images) > 0 {
		group.PromptImages, group.ImageSource = slices.Clone(prompt.Images), id
	}
	if len(app.OfficeAttachmentIDs(prompt.Text)) > 0 {
		group.OfficeSource = id
	}
	if err := group.assignRuns(MultiRunInput{Prompt: prompt.Text, Choices: in.Choices}); err != nil {
		return MultiRun{}, err
	}
	numberRepeatedRuns(group.Runs, model)
	if in.Isolate {
		if s.git == nil || s.worktrees == nil {
			return MultiRun{}, fmt.Errorf("%w: worktree creation is unavailable", ErrInvalidMultiRun)
		}
		branch := strings.TrimSpace(in.Branch)
		if source.Worktree != nil {
			group.Cwd = source.Worktree.Repo
			if branch == "" {
				group.Base = source.Worktree.Base
			}
		}
		if group.Base == "" {
			group.Base, err = s.git.ResolveWorktreeBase(ctx, group.Cwd, branch)
			if err != nil {
				return MultiRun{}, err
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// A simultaneous request may have registered the first session while
	// we read its history. Only the request that saves the group launches.
	groupID, err = s.repo.ActiveMultiRunForSession(ctx, id)
	if err != nil {
		return MultiRun{}, err
	}
	if groupID != "" {
		return s.repo.GetMultiRun(ctx, groupID)
	}
	if err := s.repo.SaveMultiRun(ctx, group); err != nil {
		return MultiRun{}, err
	}
	s.active[group.ID] = true
	worker := group
	worker.Runs = slices.Clone(group.Runs)
	go s.launchMembers(worker, 1)
	return group, nil
}

func numberRepeatedRuns(runs []MultiRunEntry, model string) {
	attempt := 0
	for i := range runs {
		if runs[i].Model == model {
			attempt++
			runs[i].Attempt = attempt
		}
	}
	if attempt == 1 {
		runs[0].Attempt = 0
	}
}

func (s *MultiRuns) firstRunPrompt(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, domain.Item, error) {
	source, err := s.sessions.GetSession(ctx, id)
	if err != nil {
		return source, domain.Item{}, err
	}
	unavailable := fmt.Errorf("%w: open the completed first reply of a Native chat", ErrInvalidMultiRun)
	if s.history == nil || source.Agent != domain.AgentNative || source.ParentID != "" ||
		!source.ArchivedAt.IsZero() || fusionBusy(source) || (source.Worktree != nil && source.Worktree.Removed) {
		return source, domain.Item{}, unavailable
	}

	var before domain.Seq
	var prompt, started, ended domain.Event
	for {
		page, err := s.history.HistoryPage(ctx, id, before, 128)
		if err != nil {
			return source, domain.Item{}, err
		}
		for _, event := range page.Events {
			switch event.Type {
			case domain.EventTurnStarted:
				if event.Session != nil && (started.Session == nil || event.Seq < started.Seq) {
					started = event
				}
			case domain.EventTurnEnded:
				if ended.Type == "" || event.Seq > ended.Seq {
					ended = event
				}
			case domain.EventItemUpdated:
				if event.Item == nil || event.Item.Kind != domain.ItemUserMessage {
					continue
				}
				if prompt.Item != nil && prompt.Item.ID != event.Item.ID {
					return source, domain.Item{}, unavailable
				}
				if prompt.Item == nil || event.Seq > prompt.Seq {
					prompt = event
				}
			}
		}
		if !page.HasMore {
			break
		}
		before = page.Before
	}
	if prompt.Item == nil || ended.Seq <= prompt.Seq || !validFusionResult(ended.Result) {
		return source, domain.Item{}, unavailable
	}
	if len(prompt.Item.Images) > 0 && s.images == nil {
		return source, domain.Item{}, fmt.Errorf("%w: copying prompt attachments is unavailable", ErrInvalidMultiRun)
	}
	if started.Session != nil {
		source.Model, source.Effort = started.Session.Model, started.Session.Effort
	}
	return source, *prompt.Item, nil
}
