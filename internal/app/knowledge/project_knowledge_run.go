package knowledge

import (
	"context"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type ProjectEntryRun struct {
	Revision    int64            `json:"revision"`
	Target      string           `json:"target"`
	Intent      string           `json:"intent,omitempty"`
	Session     domain.SessionID `json:"sessionId,omitempty"`
	TokenBudget *int64           `json:"tokenBudget,omitempty"` // Presence starts a goal; zero means no budget.
}

type ProjectEntryRunResult struct {
	Session domain.SessionID `json:"sessionId"`
	Queued  bool             `json:"queued,omitempty"`
	Error   string           `json:"error,omitempty"`
}

type ProjectKnowledgeRuns struct {
	knowledge *ProjectKnowledge
	sessions  *app.Manager
	worktrees *app.Worktrees
	queue     *app.MessageQueue
}

func NewProjectKnowledgeRuns(knowledge *ProjectKnowledge, sessions *app.Manager, worktrees *app.Worktrees, queue *app.MessageQueue) *ProjectKnowledgeRuns {
	return &ProjectKnowledgeRuns{knowledge: knowledge, sessions: sessions, worktrees: worktrees, queue: queue}
}

func (r *ProjectKnowledgeRuns) Run(ctx context.Context, scope ProjectKnowledgeScope, id string, input ProjectEntryRun) (ProjectEntryRunResult, error) {
	entry, err := r.knowledge.Get(ctx, scope, id)
	if err != nil {
		return ProjectEntryRunResult{}, err
	}
	if entry.Revision != input.Revision {
		return ProjectEntryRunResult{}, ErrProjectEntryChanged
	}
	var prompt string
	if input.Intent != "" && input.Intent != "implement" && (input.Intent != "improve" || entry.Kind != domain.ProjectPlan) {
		return ProjectEntryRunResult{}, fmt.Errorf("%w: improvement requires a plan", domain.ErrInvalidProjectEntry)
	}
	if input.TokenBudget != nil && (entry.Kind != domain.ProjectPlan || input.Intent == "improve" ||
		(input.Target != "new" && input.Target != "worktree") || *input.TokenBudget < 0) {
		return ProjectEntryRunResult{}, fmt.Errorf("%w: run a plan as a goal in a new session or worktree with a nonnegative token budget", domain.ErrInvalidProjectEntry)
	}
	switch entry.Kind {
	case domain.ProjectPlan:
		prompt = "Implement this project plan."
		if input.Intent == "improve" {
			prompt = "Review this project plan against the repository. Propose concrete improvements and ask before applying them to the plan or workspace."
		}
		prompt += "\n\nSaved project plan ID: " + entry.ID + ". Use project_knowledge to read its latest revision before updating the plan."
	case domain.ProjectTodo:
		prompt = "Work on this project todo."
	default:
		return ProjectEntryRunResult{}, fmt.Errorf("%w: select a todo or plan", domain.ErrInvalidProjectEntry)
	}
	prompt += "\n\n# " + entry.Title
	if entry.Body != "" {
		prompt += "\n\n" + entry.Body
	}
	if input.Target == "current" {
		return r.queueForProject(ctx, scope, entry, input.Session, prompt)
	}
	if input.Target == "linked" {
		if entry.SessionID == "" {
			return ProjectEntryRunResult{}, ErrProjectPlanSession
		}
		return r.queueForProject(ctx, scope, entry, entry.SessionID, prompt)
	}
	var session domain.SessionSnapshot
	switch input.Target {
	case "new":
		session, err = r.sessions.CreateSession(ctx, domain.AgentNative, scope.Folder)
	case "worktree":
		if !scope.Git || r.worktrees == nil {
			return ProjectEntryRunResult{}, fmt.Errorf("%w: a worktree requires a Git project", domain.ErrInvalidProjectEntry)
		}
		session, err = r.worktrees.CreateFromBranch(ctx, domain.AgentNative, scope.Folder, string(entry.Kind)+"-"+app.RandomID()[:12], "")
	default:
		return ProjectEntryRunResult{}, fmt.Errorf("%w: choose Current session, New session or New worktree", domain.ErrInvalidProjectEntry)
	}
	if err != nil {
		return ProjectEntryRunResult{}, err
	}
	result := ProjectEntryRunResult{Session: session.ID}
	if _, err = r.sessions.RenameSession(ctx, session.ID, entry.Title); err == nil {
		err = r.linkRun(ctx, scope, entry, session.ID)
	}
	if err == nil {
		if input.TokenBudget != nil {
			err = r.sessions.ChangeNativeGoal(ctx, session.ID, app.GoalCommand{
				Kind: "set", Objective: prompt, Budget: *input.TokenBudget, SavedPlan: true,
			}, nil)
		} else {
			err = r.sessions.SendMessage(ctx, session.ID, prompt)
		}
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result, nil
}

func (r *ProjectKnowledgeRuns) linkRun(ctx context.Context, scope ProjectKnowledgeScope, entry domain.ProjectEntry, session domain.SessionID) error {
	if entry.Kind != domain.ProjectPlan {
		return nil
	}
	_, err := r.knowledge.LinkPlanSession(ctx, scope, entry.ID, entry.Revision, session)
	return err
}

func (r *ProjectKnowledgeRuns) queueForProject(ctx context.Context, scope ProjectKnowledgeScope, entry domain.ProjectEntry, id domain.SessionID, prompt string) (ProjectEntryRunResult, error) {
	session, err := r.sessions.GetSession(ctx, id)
	if err != nil {
		return ProjectEntryRunResult{}, err
	}
	folder := session.Cwd
	if session.Worktree != nil {
		folder = session.Worktree.Repo
	}
	project, err := r.knowledge.Resolve(ctx, folder)
	if err != nil {
		return ProjectEntryRunResult{}, err
	}
	if r.queue == nil || session.Agent != domain.AgentNative || session.ChatWorkspace != "" || session.FolderGone ||
		!session.ArchivedAt.IsZero() || (session.Worktree != nil && session.Worktree.Removed) || project.Folder != scope.Folder {
		return ProjectEntryRunResult{}, fmt.Errorf("%w: select an open Native session in this project", domain.ErrInvalidProjectEntry)
	}
	if err := r.linkRun(ctx, scope, entry, id); err != nil {
		return ProjectEntryRunResult{}, err
	}
	if _, err := r.queue.Add(ctx, id, prompt, nil); err != nil {
		return ProjectEntryRunResult{}, err
	}
	return ProjectEntryRunResult{Session: id, Queued: true}, nil
}
