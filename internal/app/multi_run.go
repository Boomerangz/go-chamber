package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidMultiRun  = errors.New("invalid multi-run")
	ErrMultiRunNotFound = errors.New("multi-run not found")
)

const (
	maxMultiRunVariants = 5
	maxRunsPerVariant   = 5
)

type MultiRunInput struct {
	Name             string            `json:"name"`
	Cwd              string            `json:"cwd"`
	Prompt           string            `json:"prompt"`
	Models           []string          `json:"models"`
	Choices          []MultiRunChoice  `json:"choices"`
	Variants         []MultiRunVariant `json:"variants"`
	Isolate          bool              `json:"isolate"`
	Branch           string            `json:"branch"`
	AutoFusionModel  string            `json:"autoFusionModel"`
	AutoFusionEffort string            `json:"autoFusionEffort"`
}

type MultiRunVariant struct {
	Prompt  string           `json:"prompt"`
	Models  []string         `json:"models"`
	Choices []MultiRunChoice `json:"choices"`
}

type MultiRunChoice struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

type MultiRun struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Cwd           string            `json:"cwd"`
	Prompt        string            `json:"prompt"`
	Prompts       []string          `json:"prompts,omitempty"`
	PromptImages  []string          `json:"promptImages,omitempty"`
	ImageSource   domain.SessionID  `json:"imageSource,omitempty"`
	OfficeSource  domain.SessionID  `json:"officeSource,omitempty"`
	CreatedAt     time.Time         `json:"createdAt"`
	Base          string            `json:"base,omitempty"`
	Runs          []MultiRunEntry   `json:"runs"`
	Fusions       []FusionEntry     `json:"fusions,omitempty"`
	Updating      bool              `json:"updating,omitempty"`
	KeptSessionID domain.SessionID  `json:"keptSessionId,omitempty"`
	KeepStatus    string            `json:"keepStatus,omitempty"`
	Cleanup       []MultiRunCleanup `json:"cleanup,omitempty"`
}

type MultiRunEntry struct {
	Model     string                  `json:"model"`
	Effort    string                  `json:"effort,omitempty"`
	Variant   int                     `json:"variant,omitempty"`
	Attempt   int                     `json:"attempt,omitempty"`
	Status    string                  `json:"status"`
	SessionID domain.SessionID        `json:"sessionId,omitempty"`
	Error     string                  `json:"error,omitempty"`
	Session   *domain.SessionSnapshot `json:"session,omitempty"`
	Reply     string                  `json:"reply,omitempty"`
	Ready     bool                    `json:"ready,omitempty"`
}

type MultiRunMembership struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cwd  string `json:"cwd"`
}

type MultiRunRepo interface {
	SaveMultiRun(context.Context, MultiRun) error
	GetMultiRun(context.Context, string) (MultiRun, error)
	ListMultiRuns(context.Context) ([]MultiRun, error)
	ActiveMultiRunForSession(context.Context, domain.SessionID) (string, error)
	MultiRunMembership(context.Context) (map[domain.SessionID]MultiRunMembership, error)
}

type MultiRunSessions interface {
	CreateSession(context.Context, domain.AgentKind, string) (domain.SessionSnapshot, error)
	GetSession(context.Context, domain.SessionID) (domain.SessionSnapshot, error)
	ListSessions(context.Context) ([]domain.SessionSnapshot, error)
	Models(context.Context, domain.AgentKind) ([]ModelInfo, error)
	SetModel(context.Context, domain.SessionID, string, string) (domain.SessionSnapshot, error)
	RenameSession(context.Context, domain.SessionID, string) (domain.SessionSnapshot, error)
	ArchiveSession(context.Context, domain.SessionID) (domain.SessionSnapshot, error)
	SendMessage(context.Context, domain.SessionID, string) error
	SendInput(context.Context, domain.SessionID, string, []Image) error
	MultiRunMembershipChanged(domain.SessionID)
}

type MultiRunImageCopier interface {
	CopyImages(context.Context, domain.SessionID, domain.SessionID, []string) ([]Image, error)
}

type MultiRunOfficeCopier interface {
	CopyOfficeAttachments(context.Context, domain.SessionID, domain.SessionID, []string) error
}

type MultiRunGit interface {
	ResolveWorktreeBase(ctx context.Context, cwd, branch string) (string, error)
	AddWorktreeAt(ctx context.Context, repo, path, branch, base string) (domain.Worktree, error)
}

type MultiRuns struct {
	ctx       context.Context
	repo      MultiRunRepo
	sessions  MultiRunSessions
	worktrees *Worktrees
	git       MultiRunGit
	history   HistoryPager
	images    MultiRunImageCopier
	office    MultiRunOfficeCopier
	mu        sync.Mutex
	active    map[string]bool
}

func NewMultiRuns(ctx context.Context, repo MultiRunRepo, sessions MultiRunSessions, worktrees *Worktrees, git MultiRunGit, history HistoryPager, images MultiRunImageCopier) *MultiRuns {
	return &MultiRuns{ctx: ctx, repo: repo, sessions: sessions, worktrees: worktrees, git: git, history: history, images: images, active: make(map[string]bool)}
}

func (s *MultiRuns) WithOfficeAttachments(copier MultiRunOfficeCopier) *MultiRuns {
	s.office = copier
	return s
}

func (s *MultiRuns) Start(ctx context.Context, in MultiRunInput) (MultiRun, error) {
	in.Name, in.Cwd = strings.TrimSpace(in.Name), strings.TrimSpace(in.Cwd)
	if in.Name == "" || len(in.Name) > 120 || strings.ContainsAny(in.Name, "\n\r") {
		return MultiRun{}, fmt.Errorf("%w: enter a one-line group name", ErrInvalidMultiRun)
	}
	if in.AutoFusionModel == "" && in.AutoFusionEffort != "" {
		return MultiRun{}, fmt.Errorf("%w: select an automatic Fusion model before choosing its effort", ErrInvalidMultiRun)
	}
	group := MultiRun{ID: randomID(), Name: in.Name, Cwd: in.Cwd, CreatedAt: time.Now().UTC()}
	if err := group.assignRuns(in); err != nil {
		return MultiRun{}, err
	}
	if _, err := domain.NewSession(domain.SessionID(group.ID), domain.AgentNative, group.Cwd); err != nil {
		return MultiRun{}, err
	}
	if in.Isolate {
		if s.git == nil || s.worktrees == nil {
			return MultiRun{}, fmt.Errorf("%w: worktree creation is unavailable", ErrInvalidMultiRun)
		}
		base, err := s.git.ResolveWorktreeBase(ctx, group.Cwd, strings.TrimSpace(in.Branch))
		if err != nil {
			return MultiRun{}, err
		}
		group.Base = base
	}
	if in.AutoFusionModel != "" {
		group.Fusions = []FusionEntry{{
			ID: randomID(), Automatic: true,
			MultiRunEntry: MultiRunEntry{Model: in.AutoFusionModel, Effort: in.AutoFusionEffort, Status: "waiting"},
		}}
	}
	s.mu.Lock()
	s.active[group.ID] = true
	for _, fusion := range group.Fusions {
		s.active[fusion.ID] = true
	}
	s.mu.Unlock()
	if err := s.repo.SaveMultiRun(ctx, group); err != nil {
		s.finish(group.ID)
		for _, fusion := range group.Fusions {
			s.finish(fusion.ID)
		}
		return MultiRun{}, err
	}
	worker := group
	worker.Runs = slices.Clone(group.Runs)
	go s.launch(worker)
	return group, nil
}

func (g *MultiRun) assignRuns(in MultiRunInput) error {
	variants := in.Variants
	if len(variants) == 0 {
		variants = []MultiRunVariant{{Prompt: in.Prompt, Models: in.Models, Choices: in.Choices}}
	} else if in.Prompt != "" || len(in.Models) != 0 || len(in.Choices) != 0 {
		return fmt.Errorf("%w: supply a shared prompt or prompt variants", ErrInvalidMultiRun)
	}
	if len(variants) > maxMultiRunVariants {
		return fmt.Errorf("%w: a group can use up to five prompt variants", ErrInvalidMultiRun)
	}
	for i, variant := range variants {
		choices, err := variant.runChoices(len(g.PromptImages) > 0)
		if err != nil {
			return err
		}
		number := 0
		if len(variants) == 1 {
			g.Prompt = variant.Prompt
		} else {
			number = i + 1
			g.Prompts = append(g.Prompts, variant.Prompt)
		}
		counts, attempts := make(map[string]int), make(map[string]int)
		for _, choice := range choices {
			counts[choice.Model]++
		}
		for _, choice := range choices {
			run := MultiRunEntry{Model: choice.Model, Effort: choice.Effort, Variant: number, Status: "queued"}
			if counts[choice.Model] > 1 {
				attempts[choice.Model]++
				run.Attempt = attempts[choice.Model]
			}
			g.Runs = append(g.Runs, run)
		}
	}
	if len(g.Runs) < 2 {
		return fmt.Errorf("%w: select at least two runs", ErrInvalidMultiRun)
	}
	return nil
}

func (variant MultiRunVariant) runChoices(hasImages bool) ([]MultiRunChoice, error) {
	if (strings.TrimSpace(variant.Prompt) == "" && !hasImages) || len(variant.Models)+len(variant.Choices) == 0 {
		return nil, fmt.Errorf("%w: each variant needs a prompt and at least one model", ErrInvalidMultiRun)
	}
	if len(variant.Models) > 0 && len(variant.Choices) > 0 {
		return nil, fmt.Errorf("%w: supply model IDs or model settings for a prompt", ErrInvalidMultiRun)
	}
	if len(variant.Models)+len(variant.Choices) > maxRunsPerVariant {
		return nil, fmt.Errorf("%w: a prompt can launch up to five runs", ErrInvalidMultiRun)
	}
	if len(variant.Choices) > 0 {
		for _, choice := range variant.Choices {
			if choice.Model == "" {
				return nil, fmt.Errorf("%w: choose a model for every run", ErrInvalidMultiRun)
			}
		}
		return variant.Choices, nil
	}
	seen := make(map[string]bool)
	choices := make([]MultiRunChoice, 0, len(variant.Models))
	for _, model := range variant.Models {
		if model == "" || seen[model] {
			return nil, fmt.Errorf("%w: use model settings to launch the same model twice", ErrInvalidMultiRun)
		}
		seen[model] = true
		choices = append(choices, MultiRunChoice{Model: model})
	}
	return choices, nil
}

func (s *MultiRuns) launch(group MultiRun) {
	if len(group.Fusions) == 0 {
		s.launchMembers(group, 0)
		return
	}
	fusion := group.Fusions[0]
	defer s.finish(fusion.ID)
	if s.launchMembers(group, 0) {
		s.waitAutoFusion(group.ID, fusion)
	}
}

func (s *MultiRuns) launchMembers(group MultiRun, from int) bool {
	defer s.finish(group.ID)
	available, err := s.sessions.Models(s.ctx, domain.AgentNative)
	models := make(map[string]ModelInfo, len(available))
	for _, model := range available {
		models[model.ID] = model
	}
	for i := from; i < len(group.Runs); i++ {
		run := &group.Runs[i]
		model, listed := models[run.Model]
		switch {
		case err != nil:
			run.Error = err.Error()
		case !listed:
			run.Error = "The selected model is no longer available."
		case len(group.PromptImages) > 0 && model.Images != nil && !*model.Images:
			run.Error = "The selected model does not accept images."
		case run.Effort != "" && !slices.Contains(model.Efforts, run.Effort):
			run.Error = "The selected reasoning effort is unavailable for this model."
		default:
			run.Error = s.launchMember(group, i, model.Name)
		}
		run.Status = "launched"
		if run.Error != "" {
			run.Status = "failed"
		}
		if err := s.saveMember(group.ID, i, *run); err != nil {
			return false
		}
	}
	return true
}

// The group already exists and each member records its session ID before
// sending. A restarted server can show an interrupted launch without re-sending.
func (s *MultiRuns) launchMember(group MultiRun, i int, label string) string {
	session, err := s.createRunSession(group.Cwd, group.Base, fmt.Sprintf("multi-%s-%s", group.ID, randomID()[:8]))
	if err != nil {
		return err.Error()
	}
	run := &group.Runs[i]
	run.SessionID = session.ID
	if err := s.saveMember(group.ID, i, *run); err != nil {
		return err.Error()
	}
	if _, err := s.sessions.SetModel(s.ctx, session.ID, run.Model, run.Effort); err != nil {
		return err.Error()
	}
	if label == "" {
		label = run.Model
	}
	if run.Attempt > 0 {
		label = fmt.Sprintf("%s #%d", label, run.Attempt)
	}
	if run.Effort != "" {
		label += " · " + run.Effort
	}
	prompt := group.Prompt
	if run.Variant > 0 {
		prompt = group.Prompts[run.Variant-1]
		label = fmt.Sprintf("Variant %c · %s", 'A'+run.Variant-1, label)
	}
	_, _ = s.sessions.RenameSession(s.ctx, session.ID, multiRunText(group.Name+" · "+label, 120))
	if err := s.sendMultiRunPrompt(group, session.ID, prompt); err != nil {
		return err.Error()
	}
	return ""
}

func (s *MultiRuns) saveMember(id string, index int, member MultiRunEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.repo.GetMultiRun(s.ctx, id)
	if err != nil {
		return err
	}
	changed := current.Runs[index].SessionID != member.SessionID
	current.Runs[index] = member
	if err := s.repo.SaveMultiRun(s.ctx, current); err != nil {
		return err
	}
	if changed {
		s.sessions.MultiRunMembershipChanged(member.SessionID)
	}
	return nil
}

func (s *MultiRuns) createRunSession(cwd, base, name string) (domain.SessionSnapshot, error) {
	if base == "" {
		return s.sessions.CreateSession(s.ctx, domain.AgentNative, cwd)
	}
	return s.worktrees.start(s.ctx, domain.AgentNative, cwd, name, func(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
		return s.git.AddWorktreeAt(context.WithoutCancel(ctx), repo, path, branch, base)
	}, true)
}

func (s *MultiRuns) finish(id string) {
	s.mu.Lock()
	delete(s.active, id)
	s.mu.Unlock()
}

func (s *MultiRuns) List(ctx context.Context) ([]MultiRun, error) {
	return s.repo.ListMultiRuns(ctx)
}

func (s *MultiRuns) Membership(ctx context.Context) (map[domain.SessionID]MultiRunMembership, error) {
	return s.repo.MultiRunMembership(ctx)
}

func (m *Manager) MultiRunMembershipChanged(id domain.SessionID) {
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventMultiRunMembership})
}

func (s *MultiRuns) Detail(ctx context.Context, id string) (MultiRun, error) {
	group, active, err := s.readGroupStatus(ctx, id)
	if err != nil {
		return group, err
	}
	group.Updating = groupUpdating(group, active)
	if group.KeepStatus == "running" && !active[id] {
		group.KeepStatus = "partial"
	}
	for i := range group.Runs {
		if err := s.describeRun(ctx, &group.Runs[i], active[id]); err != nil {
			return MultiRun{}, err
		}
	}
	for i := range group.Fusions {
		fusion := &group.Fusions[i]
		if err := s.describeRun(ctx, &fusion.MultiRunEntry, active[fusion.ID]); err != nil {
			return MultiRun{}, err
		}
	}
	group.Runs = slices.DeleteFunc(group.Runs, archivedMember)
	group.Fusions = slices.DeleteFunc(group.Fusions, func(entry FusionEntry) bool { return archivedMember(entry.MultiRunEntry) })
	return group, nil
}

func archivedMember(entry MultiRunEntry) bool {
	return entry.Session != nil && !entry.Session.ArchivedAt.IsZero()
}

func (s *MultiRuns) readGroupStatus(ctx context.Context, id string) (MultiRun, map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.repo.GetMultiRun(ctx, id)
	active := make(map[string]bool, 1+len(group.Fusions))
	active[id] = s.active[id]
	for _, fusion := range group.Fusions {
		active[fusion.ID] = s.active[fusion.ID]
	}
	return group, active, err
}

func (s *MultiRuns) describeRun(ctx context.Context, run *MultiRunEntry, active bool) error {
	if !active && run.Status == "waiting" {
		run.Status, run.Error = "failed", "Automatic fusion was interrupted by a server restart."
	}
	if !active && run.Status == "queued" {
		run.Status, run.Error = "failed", "Launch was interrupted. Open any created session to continue."
	}
	if run.SessionID == "" {
		return nil
	}
	session, err := s.sessions.GetSession(ctx, run.SessionID)
	if errors.Is(err, ErrSessionNotFound) {
		run.Status, run.Error = "removed", "Session removed."
		return nil
	}
	if err != nil {
		return err
	}
	run.Session = &session
	if !session.ArchivedAt.IsZero() {
		return nil
	}
	result, err := s.lastRunResult(ctx, run.SessionID)
	run.Ready = run.Status == "launched" && !fusionBusy(session) && validFusionResult(result)
	if result != nil {
		run.Reply = multiRunText(result.Text, 6000)
		if run.Error == "" {
			run.Error = result.Error
		}
	}
	return err
}

func (s *MultiRuns) lastRunResult(ctx context.Context, id domain.SessionID) (*domain.TurnResult, error) {
	result, _, err := s.runOutcome(ctx, id, false)
	return result, err
}

func (s *MultiRuns) runOutcome(ctx context.Context, id domain.SessionID, currentOnly bool) (*domain.TurnResult, bool, error) {
	if s.history == nil {
		return nil, false, nil
	}
	page, err := s.history.HistoryPage(ctx, id, 0, 32)
	if err != nil {
		return nil, false, err
	}
	for j := len(page.Events) - 1; j >= 0; j-- {
		event := page.Events[j]
		if event.Type == domain.EventTurnEnded && (currentOnly || event.Result != nil) {
			return event.Result, true, nil
		}
		if currentOnly && event.Type == domain.EventTurnStarted {
			break
		}
	}
	return nil, false, nil
}

func multiRunText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}
