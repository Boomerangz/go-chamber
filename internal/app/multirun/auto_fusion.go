package multirun

import (
	"errors"
	"slices"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *MultiRuns) waitAutoFusion(id string, fusion FusionEntry) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for s.autoFusionActive(fusion.ID) {
		group, active, err := s.readGroupStatus(s.ctx, id)
		if err != nil {
			return
		}
		if !groupUpdating(group, active) {
			sources, waiting, err := s.autoFusionSources(group.Runs)
			if err != nil || !waiting {
				fusion.Sources = sources
				fusion.Status, fusion.Error = "queued", ""
				if err != nil {
					fusion.Status, fusion.Error = "failed", err.Error()
				} else if len(sources) == 0 {
					fusion.Status, fusion.Error = "failed", "Automatic fusion found no completed replies."
				}
				claimed, err := s.claimAutoFusion(group, fusion)
				if err != nil {
					return
				}
				if claimed {
					if fusion.Status == "queued" {
						s.launchFusion(group, fusion, "")
					}
					return
				}
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *MultiRuns) claimAutoFusion(checked MultiRun, fusion FusionEntry) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.repo.GetMultiRun(s.ctx, checked.ID)
	if err != nil {
		return false, err
	}
	if groupUpdating(current, s.active) || !slices.Equal(current.Runs, checked.Runs) {
		return false, nil
	}
	for _, source := range fusion.Sources {
		session, err := s.sessions.GetSession(s.ctx, source)
		if errors.Is(err, app.ErrSessionNotFound) || !session.ArchivedAt.IsZero() {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	index := slices.IndexFunc(current.Fusions, func(entry FusionEntry) bool {
		return entry.ID == fusion.ID && entry.Status == "waiting"
	})
	if index < 0 {
		return false, ErrMultiRunNotFound
	}
	current.Fusions[index] = fusion
	return true, s.repo.SaveMultiRun(s.ctx, current)
}

func (s *MultiRuns) autoFusionActive(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx.Err() == nil && s.active[id]
}

func (s *MultiRuns) autoFusionSources(runs []MultiRunEntry) (ids []domain.SessionID, waiting bool, err error) {
	var members []domain.SessionID
	for _, run := range runs {
		if run.Status != "launched" {
			continue
		}
		session, err := s.sessions.GetSession(s.ctx, run.SessionID)
		if errors.Is(err, app.ErrSessionNotFound) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if !session.ArchivedAt.IsZero() {
			continue
		}
		if fusionWorking(session) {
			return nil, true, nil
		}
		if session.Status == domain.StatusInterrupted {
			continue
		}
		members = append(members, session.ID)
		result, ended, err := s.runOutcome(s.ctx, session.ID, true)
		if err != nil || !ended {
			return nil, !ended, err
		}
		if validFusionResult(result) {
			ids = append(ids, session.ID)
		}
	}
	parents, err := s.busyFusionParents()
	if err != nil {
		return nil, false, err
	}
	for _, member := range members {
		if parents[member] {
			return nil, true, nil
		}
	}
	return ids, false, nil
}
