package nativecore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrTeamTaskNotFound = errors.New("team task not found")
	ErrTeamTaskStale    = errors.New("team task changed; reload latest revision")
	ErrTeamUnauthorized = errors.New("not authorized for this team task action")
	ErrTeamTaskBlocked  = errors.New("team task has unfinished dependencies")
	ErrTeamTaskLimit    = errors.New("team board active task limit reached")
	ErrTeamInvalid      = errors.New("invalid team task operation")
)

type TeamRepo interface {
	Board(ctx context.Context, root domain.SessionID) ([]domain.TeamTask, error)
	CreateTask(ctx context.Context, root domain.SessionID, build func(id domain.TeamTaskID, existing []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error)
	UpdateTask(ctx context.Context, root domain.SessionID, id domain.TeamTaskID, expectedRevision int64, mutate func(current domain.TeamTask, existing []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error)
}

type TeamSessionReader interface {
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
}

type TeamCreateInput struct {
	Subject     string              `json:"subject"`
	Description string              `json:"description,omitempty"`
	BlockedBy   []domain.TeamTaskID `json:"blockedBy,omitempty"`
	WriteScopes []string            `json:"writeScopes,omitempty"`
}

type TeamListFilter struct {
	Status  domain.TeamTaskStatus `json:"status,omitempty"`
	Owner   string                `json:"owner,omitempty"`
	Unowned bool                  `json:"unowned,omitempty"`
}

type TeamUpdateInput struct {
	ID               domain.TeamTaskID    `json:"id"`
	ExpectedRevision int64                `json:"expectedRevision"`
	Action           string               `json:"action"`
	Subject          *string              `json:"subject,omitempty"`
	Description      *string              `json:"description,omitempty"`
	BlockedBy        *[]domain.TeamTaskID `json:"blockedBy,omitempty"`
	WriteScopes      *[]string            `json:"writeScopes,omitempty"`
	Owner            *string              `json:"owner,omitempty"`
}

type TeamBoards struct {
	repo     TeamRepo
	sessions TeamSessionReader
	bus      app.EventBus
	now      func() time.Time
}

func NewTeamBoards(repo TeamRepo, sessions TeamSessionReader, bus app.EventBus, now func() time.Time) *TeamBoards {
	if now == nil {
		now = time.Now
	}
	return &TeamBoards{repo: repo, sessions: sessions, bus: bus, now: now}
}

func (b *TeamBoards) resolveMember(ctx context.Context, caller domain.SessionID) (root, member domain.SessionSnapshot, err error) {
	if caller == "" || b.sessions == nil || b.repo == nil {
		return domain.SessionSnapshot{}, domain.SessionSnapshot{}, ErrTeamInvalid
	}
	member, err = b.sessions.Get(ctx, caller)
	if err != nil {
		return domain.SessionSnapshot{}, domain.SessionSnapshot{}, err
	}
	if member.Agent != domain.AgentNative || !member.ArchivedAt.IsZero() {
		return domain.SessionSnapshot{}, domain.SessionSnapshot{}, fmt.Errorf("%w: active Native session required", ErrTeamUnauthorized)
	}
	rootIDStr, err := domain.ResolveParentChainRoot(string(caller), func(id string) (string, bool, error) {
		snap, getErr := b.sessions.Get(ctx, domain.SessionID(id))
		if errors.Is(getErr, app.ErrSessionNotFound) {
			return "", false, nil
		}
		if getErr != nil {
			return "", false, getErr
		}
		if snap.Agent != domain.AgentNative || !snap.ArchivedAt.IsZero() {
			return "", false, fmt.Errorf("%w: Native ancestor chain required", ErrTeamUnauthorized)
		}
		return string(snap.ParentID), true, nil
	}, 16)
	if err != nil {
		return domain.SessionSnapshot{}, domain.SessionSnapshot{}, err
	}
	root, err = b.sessions.Get(ctx, domain.SessionID(rootIDStr))
	if err != nil {
		return domain.SessionSnapshot{}, domain.SessionSnapshot{}, err
	}
	return root, member, nil
}

func teamOwnerName(root, member domain.SessionSnapshot) string {
	if member.ID == root.ID {
		return "lead"
	}
	if title := strings.TrimSpace(member.Title); title != "" {
		return title
	}
	return string(member.ID)
}

func buildTeamViews(tasks []domain.TeamTask) []domain.TeamTaskView {
	byID := make(map[domain.TeamTaskID]domain.TeamTask, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	views := make([]domain.TeamTaskView, 0, len(tasks))
	for _, t := range tasks {
		views = append(views, buildTeamView(t, tasks, byID))
	}
	return views
}

func buildTeamView(t domain.TeamTask, all []domain.TeamTask, byID map[domain.TeamTaskID]domain.TeamTask) domain.TeamTaskView {
	blocked := false
	for _, dep := range t.BlockedBy {
		if d, ok := byID[dep]; !ok || d.Status != domain.TeamTaskCompleted {
			blocked = true
			break
		}
	}
	ready := t.Status == domain.TeamTaskPending && !blocked
	var warnings []string
	if t.Status != domain.TeamTaskDeleted && t.Status != domain.TeamTaskCompleted && len(t.WriteScopes) > 0 {
		for _, other := range all {
			if other.ID == t.ID || other.Status != domain.TeamTaskInProgress || len(other.WriteScopes) == 0 {
				continue
			}
			for _, a := range t.WriteScopes {
				matched := false
				for _, scope := range other.WriteScopes {
					if domain.WriteScopeOverlap(a, scope) {
						warnings = append(warnings, fmt.Sprintf("writeScope %q overlaps with in-progress %s (%q)", a, other.ID, scope))
						matched = true
						break
					}
				}
				if matched {
					break
				}
			}
		}
	}
	return domain.TeamTaskView{
		TeamTask:           t,
		Blocked:            blocked,
		Ready:              ready,
		WriteScopeWarnings: warnings,
	}
}

func (b *TeamBoards) Board(ctx context.Context, caller domain.SessionID) (domain.TeamBoard, error) {
	root, _, err := b.resolveMember(ctx, caller)
	if err != nil {
		return domain.TeamBoard{}, err
	}
	all, err := b.repo.Board(ctx, root.ID)
	if err != nil {
		return domain.TeamBoard{}, err
	}
	views := make([]domain.TeamTaskView, 0, len(all))
	for _, v := range buildTeamViews(all) {
		if v.Status == domain.TeamTaskDeleted {
			continue
		}
		views = append(views, v)
	}
	return domain.TeamBoard{RootID: root.ID, Tasks: views}, nil
}

func (b *TeamBoards) List(ctx context.Context, caller domain.SessionID, filter TeamListFilter) ([]domain.TeamTaskView, error) {
	if filter.Owner != "" && filter.Unowned {
		return nil, fmt.Errorf("%w: owner and unowned filters cannot be combined", ErrTeamInvalid)
	}
	if filter.Status != "" && (!domain.ValidTeamTaskStatus(filter.Status) || filter.Status == domain.TeamTaskDeleted) {
		return nil, fmt.Errorf("%w: invalid status filter %q", ErrTeamInvalid, filter.Status)
	}
	root, member, err := b.resolveMember(ctx, caller)
	if err != nil {
		return nil, err
	}
	var ownerID domain.SessionID
	var ownerLower domain.SessionID
	ownerFilter := strings.TrimSpace(filter.Owner)
	switch ownerFilter {
	case "":
	case "me":
		ownerID = member.ID
	case "lead":
		ownerID = root.ID
	default:
		ownerID = domain.SessionID(ownerFilter)
		if lower := strings.ToLower(ownerFilter); lower != ownerFilter && domain.IsWordSubagentName(lower) {
			ownerLower = domain.SessionID(lower)
		}
	}
	all, err := b.repo.Board(ctx, root.ID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.TeamTaskView, 0, min(len(all), 100))
	for _, v := range buildTeamViews(all) {
		if v.Status == domain.TeamTaskDeleted {
			continue
		}
		if filter.Status != "" && v.Status != filter.Status {
			continue
		}
		if filter.Unowned && v.OwnerID != "" {
			continue
		}
		if ownerID != "" && v.OwnerID != ownerID && (ownerLower == "" || v.OwnerID != ownerLower) {
			continue
		}
		out = append(out, v)
		if len(out) >= 100 {
			break
		}
	}
	return out, nil
}

func (b *TeamBoards) Get(ctx context.Context, caller domain.SessionID, id domain.TeamTaskID) (domain.TeamTaskView, error) {
	if _, err := domain.ParseTeamTaskID(id); err != nil {
		return domain.TeamTaskView{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
	}
	root, _, err := b.resolveMember(ctx, caller)
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	all, err := b.repo.Board(ctx, root.ID)
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	for _, v := range buildTeamViews(all) {
		if v.ID == id {
			return v, nil
		}
	}
	return domain.TeamTaskView{}, ErrTeamTaskNotFound
}

func (b *TeamBoards) Create(ctx context.Context, caller domain.SessionID, input TeamCreateInput) (domain.TeamTaskView, error) {
	root, _, err := b.resolveMember(ctx, caller)
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	scopes, err := domain.NormalizeWriteScopes(input.WriteScopes)
	if err != nil {
		return domain.TeamTaskView{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
	}
	created, err := b.repo.CreateTask(ctx, root.ID, func(id domain.TeamTaskID, existing []domain.TeamTask) (domain.TeamTask, error) {
		active := 0
		byID := make(map[domain.TeamTaskID]domain.TeamTask, len(existing))
		for _, t := range existing {
			byID[t.ID] = t
			if t.Status != domain.TeamTaskDeleted {
				active++
			}
		}
		if active >= domain.TeamBoardMaxActiveTasks {
			return domain.TeamTask{}, ErrTeamTaskLimit
		}
		task := domain.TeamTask{
			ID:          id,
			Revision:    1,
			Subject:     strings.TrimSpace(input.Subject),
			Description: input.Description,
			Status:      domain.TeamTaskPending,
			BlockedBy:   slices.Clone(input.BlockedBy),
			WriteScopes: scopes,
			UpdatedAt:   b.now().UTC(),
		}
		if err := task.Validate(); err != nil {
			return domain.TeamTask{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
		}
		if err := domain.ValidateTeamDependencies(byID, task.ID, task.BlockedBy); err != nil {
			return domain.TeamTask{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
		}
		return task, nil
	})
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	b.publish(root.ID, created)
	all, err := b.repo.Board(ctx, root.ID)
	if err != nil {
		return buildTeamView(created, []domain.TeamTask{created}, map[domain.TeamTaskID]domain.TeamTask{created.ID: created}), nil
	}
	byID := make(map[domain.TeamTaskID]domain.TeamTask, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	return buildTeamView(created, all, byID), nil
}

func (b *TeamBoards) Update(ctx context.Context, caller domain.SessionID, input TeamUpdateInput) (domain.TeamTaskView, error) {
	if _, err := domain.ParseTeamTaskID(input.ID); err != nil {
		return domain.TeamTaskView{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
	}
	if input.ExpectedRevision < 1 {
		return domain.TeamTaskView{}, fmt.Errorf("%w: expectedRevision must be >= 1", ErrTeamInvalid)
	}
	root, member, err := b.resolveMember(ctx, caller)
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	isRoot := member.ID == root.ID

	var assignTarget *domain.SessionSnapshot
	if input.Action == "assign" {
		if !isRoot {
			return domain.TeamTaskView{}, fmt.Errorf("%w: only root may assign tasks", ErrTeamUnauthorized)
		}
		if input.Owner == nil {
			return domain.TeamTaskView{}, fmt.Errorf("%w: assign requires owner", ErrTeamInvalid)
		}
		ownerVal := strings.TrimSpace(*input.Owner)
		if ownerVal != "" {
			var targetID domain.SessionID
			switch ownerVal {
			case "me", "lead":
				targetID = root.ID
			default:
				targetID = domain.SessionID(ownerVal)
			}
			targetRoot, targetSnap, targetErr := b.resolveMember(ctx, targetID)
			if errors.Is(targetErr, app.ErrSessionNotFound) {
				if lower := strings.ToLower(ownerVal); lower != ownerVal && domain.IsWordSubagentName(lower) {
					targetRoot, targetSnap, targetErr = b.resolveMember(ctx, domain.SessionID(lower))
				}
			}
			if targetErr != nil || targetRoot.ID != root.ID {
				return domain.TeamTaskView{}, fmt.Errorf("%w: assignee must be an active Native member of this tree", ErrTeamInvalid)
			}
			assignTarget = &targetSnap
		}
	}

	updated, err := b.repo.UpdateTask(ctx, root.ID, input.ID, input.ExpectedRevision, func(cur domain.TeamTask, existing []domain.TeamTask) (domain.TeamTask, error) {
		byID := make(map[domain.TeamTaskID]domain.TeamTask, len(existing))
		for _, t := range existing {
			byID[t.ID] = t
		}
		isOwner := cur.OwnerID != "" && cur.OwnerID == member.ID
		// Authorization checks run before status/readiness checks.
		switch input.Action {
		case "claim":
			// Any active Native member may claim.
		case "release", "complete", "reopen", "edit", "delete":
			if !isRoot && !isOwner {
				return domain.TeamTask{}, fmt.Errorf("%w: only task owner or root may %s", ErrTeamUnauthorized, input.Action)
			}
		case "assign":
			if !isRoot {
				return domain.TeamTask{}, fmt.Errorf("%w: only root may assign tasks", ErrTeamUnauthorized)
			}
		default:
			return domain.TeamTask{}, fmt.Errorf("%w: unknown action %q", ErrTeamInvalid, input.Action)
		}

		if cur.Status == domain.TeamTaskDeleted {
			return domain.TeamTask{}, fmt.Errorf("%w: task %s is deleted", ErrTeamInvalid, cur.ID)
		}

		unfinished := func(deps []domain.TeamTaskID) []string {
			var missing []string
			for _, dep := range deps {
				if d, ok := byID[dep]; !ok || d.Status != domain.TeamTaskCompleted {
					missing = append(missing, string(dep))
				}
			}
			return missing
		}

		next := cur
		switch input.Action {
		case "claim":
			if cur.Status != domain.TeamTaskPending || cur.OwnerID != "" {
				return domain.TeamTask{}, fmt.Errorf("%w: task is not pending and unowned", ErrTeamInvalid)
			}
			if deps := unfinished(cur.BlockedBy); len(deps) > 0 {
				return domain.TeamTask{}, fmt.Errorf("%w: unfinished dependencies: %s", ErrTeamTaskBlocked, strings.Join(deps, ", "))
			}
			next.Status = domain.TeamTaskInProgress
			next.OwnerID = member.ID
			next.OwnerName = teamOwnerName(root, member)
		case "release":
			if cur.Status != domain.TeamTaskInProgress {
				return domain.TeamTask{}, fmt.Errorf("%w: only in_progress tasks can be released", ErrTeamInvalid)
			}
			next.Status = domain.TeamTaskPending
			next.OwnerID = ""
			next.OwnerName = ""
		case "complete":
			if cur.Status != domain.TeamTaskInProgress {
				return domain.TeamTask{}, fmt.Errorf("%w: only in_progress tasks can be completed", ErrTeamInvalid)
			}
			next.Status = domain.TeamTaskCompleted
		case "reopen":
			if cur.Status != domain.TeamTaskCompleted {
				return domain.TeamTask{}, fmt.Errorf("%w: only completed tasks can be reopened", ErrTeamInvalid)
			}
			next.Status = domain.TeamTaskPending
			next.OwnerID = ""
			next.OwnerName = ""
		case "edit":
			if input.Subject == nil && input.Description == nil && input.BlockedBy == nil && input.WriteScopes == nil {
				return domain.TeamTask{}, fmt.Errorf("%w: edit requires at least one field", ErrTeamInvalid)
			}
			if input.Subject != nil {
				next.Subject = strings.TrimSpace(*input.Subject)
			}
			if input.Description != nil {
				next.Description = *input.Description
			}
			if input.BlockedBy != nil {
				deps := slices.Clone(*input.BlockedBy)
				if err := domain.ValidateTeamDependencies(byID, cur.ID, deps); err != nil {
					return domain.TeamTask{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
				}
				next.BlockedBy = deps
			}
			if input.WriteScopes != nil {
				scopes, err := domain.NormalizeWriteScopes(*input.WriteScopes)
				if err != nil {
					return domain.TeamTask{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
				}
				next.WriteScopes = scopes
			}
		case "assign":
			if assignTarget == nil {
				if cur.Status == domain.TeamTaskCompleted {
					return domain.TeamTask{}, fmt.Errorf("%w: cannot unassign a completed task; use reopen", ErrTeamInvalid)
				}
				next.Status = domain.TeamTaskPending
				next.OwnerID = ""
				next.OwnerName = ""
			} else {
				if cur.Status == domain.TeamTaskCompleted {
					return domain.TeamTask{}, fmt.Errorf("%w: cannot assign a completed task; reopen first", ErrTeamInvalid)
				}
				if cur.Status == domain.TeamTaskPending {
					if deps := unfinished(cur.BlockedBy); len(deps) > 0 {
						return domain.TeamTask{}, fmt.Errorf("%w: unfinished dependencies: %s", ErrTeamTaskBlocked, strings.Join(deps, ", "))
					}
				}
				next.Status = domain.TeamTaskInProgress
				next.OwnerID = assignTarget.ID
				next.OwnerName = teamOwnerName(root, *assignTarget)
			}
		case "delete":
			next.Status = domain.TeamTaskDeleted
		}

		next.Revision = cur.Revision + 1
		next.UpdatedAt = b.now().UTC()
		if err := next.Validate(); err != nil {
			return domain.TeamTask{}, fmt.Errorf("%w: %w", ErrTeamInvalid, err)
		}
		return next, nil
	})
	if err != nil {
		return domain.TeamTaskView{}, err
	}
	b.publish(root.ID, updated)
	all, err := b.repo.Board(ctx, root.ID)
	if err != nil {
		return buildTeamView(updated, []domain.TeamTask{updated}, map[domain.TeamTaskID]domain.TeamTask{updated.ID: updated}), nil
	}
	byID := make(map[domain.TeamTaskID]domain.TeamTask, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	return buildTeamView(updated, all, byID), nil
}

func (b *TeamBoards) publish(rootID domain.SessionID, task domain.TeamTask) {
	if b.bus == nil {
		return
	}
	copyTask := task
	copyTask.BlockedBy = slices.Clone(task.BlockedBy)
	copyTask.WriteScopes = slices.Clone(task.WriteScopes)
	b.bus.Publish(domain.Event{
		SessionID: rootID,
		Type:      domain.EventTeamTask,
		At:        b.now().UTC(),
		TeamTask:  &copyTask,
	})
}
