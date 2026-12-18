package multirun

import (
	"context"
	"fmt"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func groupUpdating(group MultiRun, active map[string]bool) bool {
	if active[group.ID] {
		return true
	}
	return slices.ContainsFunc(group.Fusions, func(entry FusionEntry) bool {
		return entry.Status == "queued" && active[entry.ID]
	})
}

// editableGroupLocked prevents membership changes while a worker is
// submitting a run or a Fusion for this group.
func (s *MultiRuns) editableGroupLocked(ctx context.Context, id string) (MultiRun, error) {
	group, err := s.repo.GetMultiRun(ctx, id)
	if err != nil {
		return MultiRun{}, err
	}
	if groupUpdating(group, s.active) {
		return MultiRun{}, fmt.Errorf("%w: wait for the sessions to finish launching", ErrInvalidMultiRun)
	}
	if group.KeptSessionID != "" {
		return MultiRun{}, fmt.Errorf("%w: a result has already been selected for this group", ErrInvalidMultiRun)
	}
	return group, nil
}

func (s *MultiRuns) AddMember(ctx context.Context, id string, variant int, choice MultiRunChoice) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.editableGroupLocked(ctx, id)
	if err != nil {
		return err
	}
	if choice.Model == "" {
		return fmt.Errorf("%w: choose a Native model", ErrInvalidMultiRun)
	}
	if (len(group.Prompts) == 0 && variant != 0) || (len(group.Prompts) != 0 && (variant < 1 || variant > len(group.Prompts))) {
		return fmt.Errorf("%w: choose a prompt variant from this group", ErrInvalidMultiRun)
	}
	count, nextAttempt := 0, 0
	for i := range group.Runs {
		run := &group.Runs[i]
		if run.Variant != variant {
			continue
		}
		if run.Status != "failed" || run.SessionID != "" {
			count++
		}
		if run.Model == choice.Model {
			run.Attempt = max(1, run.Attempt)
			nextAttempt = max(nextAttempt, run.Attempt+1)
		}
	}
	if count >= maxRunsPerVariant {
		return fmt.Errorf("%w: a prompt can launch up to five runs", ErrInvalidMultiRun)
	}
	group.Runs = append(group.Runs, MultiRunEntry{
		Model: choice.Model, Effort: choice.Effort, Variant: variant, Attempt: nextAttempt, Status: "queued",
	})
	if err := s.repo.SaveMultiRun(ctx, group); err != nil {
		return err
	}
	s.active[id] = true
	go s.launchMembers(group, len(group.Runs)-1)
	return nil
}

func (s *MultiRuns) ChangeMember(ctx context.Context, id string, session domain.SessionID, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.editableGroupLocked(ctx, id)
	if err != nil {
		return err
	}
	run := slices.IndexFunc(group.Runs, func(entry MultiRunEntry) bool { return session != "" && session == entry.SessionID })
	fusion := slices.IndexFunc(group.Fusions, func(entry FusionEntry) bool { return session != "" && session == entry.SessionID })
	if run < 0 && fusion < 0 {
		return fmt.Errorf("%w: the session does not belong to this group", ErrInvalidMultiRun)
	}
	switch action {
	case "archive":
		_, err := s.sessions.ArchiveSession(ctx, session)
		return err
	case "detach":
		if run >= 0 {
			group.Runs = slices.Delete(group.Runs, run, run+1)
		} else {
			group.Fusions = slices.Delete(group.Fusions, fusion, fusion+1)
		}
		if err := s.repo.SaveMultiRun(ctx, group); err != nil {
			return err
		}
		s.sessions.MultiRunMembershipChanged(session)
		_, _ = s.sessions.RenameSession(ctx, session, group.Name)
		return nil
	default:
		return fmt.Errorf("%w: choose archive or detach", ErrInvalidMultiRun)
	}
}
