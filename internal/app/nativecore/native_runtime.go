package nativecore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrConversationNotFound = errors.New("native conversation not found")

type ConversationRepo interface {
	LoadConversation(context.Context, string) (domain.Conversation, error)
	SaveConversation(context.Context, domain.Conversation) error
}

var errToolTimeout = errors.New("tool call timed out")

type nativeToolTimeoutError struct {
	after time.Duration
}

func (e nativeToolTimeoutError) Error() string {
	return fmt.Sprintf("tool call timed out after %dms", e.after.Milliseconds())
}

const (
	maxTurnToolImages     = 4
	maxTurnToolImageBytes = 20 << 20
)

type NativeRuntimeConfig struct {
	SessionID            domain.SessionID
	Conversation         domain.Conversation
	Model                app.ModelClient
	ModelTurnContext     func(context.Context, string) context.Context
	Tools                app.NativeTools
	PrepareTools         func(context.Context) ([]string, error)
	ReadOnlyShell        app.NativeReadOnlyShell
	Repo                 ConversationRepo
	Instructions         string
	Cwd                  string
	ChatWorkspace        domain.SessionID
	Schedules            NativeScheduleService
	Jobs                 *NativeJobs
	Hooks                *extensions.HookRunner
	ToolPolicy           extensions.ToolPolicy
	Commands             *extensions.CommandRegistry
	Preset               domain.AgentPreset
	ContextWindow        int
	LoadTurnStepLimit    func(context.Context) (int, error)
	LoadGoalMaxAutoTurns func(context.Context) (int, error)
	LoadCompactionConfig func(context.Context) (domain.NativeCompactionConfig, error)
	LoadImages           func(context.Context, []app.Image) ([]domain.ModelImage, error)
	LoadWorkspaceFile    func(context.Context, string, int) (string, error)
	LoadProjectPins      func(context.Context) ([]domain.ProjectEntry, error)
	OfficeDir            string
	PermissionMode       string
	PermissionRule       func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error)
	StopTask             func(context.Context, string) error
	OnClose              func()
	OnInterrupt          func()
	// GoalAuditor names the model that audits goal progress; empty means
	// the conversation's own model.
	GoalAuditor string
	// OnTurnEnd runs after a turn's result is durable and announced.
	OnTurnEnd func(domain.TurnResult)
	// WorkflowAgents runs foreground Native children for declarative workflows.
	WorkflowAgents WorkflowAgents
	// AgentPages stores and resolves interactive sandboxed HTML/form pages.
	AgentPages *AgentPages
}

type NativeRuntime struct {
	cfg               NativeRuntimeConfig
	events            chan domain.Event
	eventMu           sync.RWMutex
	ctx               context.Context
	cancel            context.CancelFunc
	turnMu            sync.Mutex // Orders the end event before a following turn can start.
	mu                sync.Mutex
	backgroundMu      sync.Mutex
	background        int
	backgroundAgents  map[*backgroundAgent]struct{}
	running           bool
	acceptingSteer    bool
	closed            bool
	turnCancel        context.CancelFunc
	steering          []steered
	steerNotify       chan struct{}
	answers           map[domain.RequestID]chan app.RequestAnswer
	grants            map[nativeGrant]bool
	approvedHosts     map[string]bool
	repeat            repeatGuard
	turnDirectHuman   bool
	goalMutated       bool
	projectReferences string // Built once on the turn goroutine, never stored in history.
	// measured is what the provider counted for the request over the first
	// measuredAt messages; compactRetryAt holds off another automatic
	// compaction until the context reaches it. Only the turn goroutine
	// touches them.
	measured       int
	measuredAt     int
	measuredModel  string
	compactRetryAt int
	wg             sync.WaitGroup
	closeOnce      sync.Once
}

type nativeGrant struct {
	tool string
	args string
}

func NewNativeRuntime(cfg NativeRuntimeConfig) *NativeRuntime {
	ctx, cancel := context.WithCancel(context.Background())
	if cfg.Conversation.Usage.Messages == 0 {
		for _, message := range cfg.Conversation.Messages {
			if !message.Summary {
				cfg.Conversation.Usage.Messages++
			}
		}
	}
	return &NativeRuntime{cfg: cfg, events: make(chan domain.Event, 128), ctx: ctx, cancel: cancel, steerNotify: make(chan struct{}, 1), answers: map[domain.RequestID]chan app.RequestAnswer{}, grants: map[nativeGrant]bool{}, approvedHosts: map[string]bool{}}
}
func (r *NativeRuntime) Running() bool               { r.mu.Lock(); defer r.mu.Unlock(); return r.running }
func (r *NativeRuntime) SessionID() domain.SessionID { return r.cfg.SessionID }
func (r *NativeRuntime) SelectedSettings() (string, string, string) {
	return r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.PermissionMode
}
func (r *NativeRuntime) NativeID() string            { return r.cfg.Conversation.ID }
func (r *NativeRuntime) Events() <-chan domain.Event { return r.events }
func (r *NativeRuntime) DelegateNative(ctx context.Context, input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	delegator, ok := r.cfg.Tools.(app.NativeDelegationRuntime)
	if !ok {
		return domain.SessionSnapshot{}, app.ErrNativeDelegationUnavailable
	}
	return delegator.DelegateNative(ctx, input, title)
}

func (r *NativeRuntime) Emit(ev domain.Event) {
	r.eventMu.RLock()
	defer r.eventMu.RUnlock()
	if r.ctx.Err() != nil {
		return
	}
	ev.SessionID = r.cfg.SessionID
	select {
	case r.events <- ev:
	case <-r.ctx.Done():
	}
}
func (r *NativeRuntime) Send(ctx context.Context, turn domain.TurnID, text string) error {
	return r.send(ctx, turn, app.ExpandMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, text, nil), nil, nativeTurnOptions{})
}
func (r *NativeRuntime) SendImages(ctx context.Context, turn domain.TurnID, text string, images []app.Image) error {
	loaded, err := r.loadTurnImages(ctx, images)
	if err != nil {
		return err
	}
	return r.send(ctx, turn, app.ExpandMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, text, images), loaded, nativeTurnOptions{})
}

func (r *NativeRuntime) loadTurnImages(ctx context.Context, images []app.Image) ([]domain.ModelImage, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if r.cfg.LoadImages == nil {
		return nil, app.ErrImagesUnsupported
	}
	return r.cfg.LoadImages(ctx, images)
}

func (r *NativeRuntime) SendGoal(ctx context.Context, turn domain.TurnID, command app.GoalCommand, images []app.Image) error {
	loaded, err := r.loadTurnImages(ctx, images)
	if err != nil {
		return err
	}
	var attachmentContext string
	if command.Kind == "set" && !command.SavedPlan && (command.Draft != "" || app.HasLocalTextMarker(command.Objective) || app.HasOfficeAttachmentMarker(command.Objective)) {
		draft := command.Draft
		if draft == "" {
			draft = command.Objective
		}
		command.Objective, attachmentContext = app.SplitExpandedMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, draft, images)
	} else {
		command.Objective = app.NativeImageReferences(command.Objective, images)
	}
	if command.Kind == "set" && command.ExtraOffice != "" {
		office, _ := app.SplitExpandedMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, command.ExtraOffice, nil)
		attachmentContext += office
	}
	return r.send(ctx, turn, "", loaded, nativeTurnOptions{goal: &command, goalContext: attachmentContext})
}

// SendBackgroundResult keeps the child counted until the new parent turn is
// visible on the same event stream.
func (r *NativeRuntime) SendBackgroundResult(ctx context.Context, turn domain.TurnID, text string, delivered func()) error {
	return r.send(ctx, turn, text, nil, nativeTurnOptions{onStart: delivered, backgroundNotice: true})
}

func (r *NativeRuntime) TrackBackgroundTask() func() {
	r.changeBackgroundCount(1)
	return sync.OnceFunc(func() { r.changeBackgroundCount(-1) })
}

type backgroundAgent struct {
	id      string
	started time.Time
}

func (r *NativeRuntime) TrackBackgroundAgent(id string) func() {
	agent := &backgroundAgent{id: id, started: time.Now()}
	r.backgroundMu.Lock()
	if r.backgroundAgents == nil {
		r.backgroundAgents = make(map[*backgroundAgent]struct{})
	}
	r.backgroundAgents[agent] = struct{}{}
	r.background++
	count := r.background
	r.Emit(domain.Event{Type: domain.EventBackgroundWork, BackgroundCount: &count})
	r.backgroundMu.Unlock()
	return sync.OnceFunc(func() {
		r.backgroundMu.Lock()
		delete(r.backgroundAgents, agent)
		r.background--
		count := r.background
		r.Emit(domain.Event{Type: domain.EventBackgroundWork, BackgroundCount: &count})
		r.backgroundMu.Unlock()
	})
}

func (r *NativeRuntime) changeBackgroundCount(delta int) {
	r.backgroundMu.Lock()
	defer r.backgroundMu.Unlock()
	r.background += delta
	count := r.background
	r.Emit(domain.Event{Type: domain.EventBackgroundWork, BackgroundCount: &count})
}

type nativeTurnOptions struct {
	onStart          func()
	goal             *app.GoalCommand
	goalContext      string
	reviewResult     chan<- domain.TurnResult
	autoReview       bool
	reviewReadOnly   bool
	backgroundNotice bool
	directHuman      bool
}

func (r *NativeRuntime) send(ctx context.Context, turn domain.TurnID, text string, images []domain.ModelImage, options nativeTurnOptions) error {
	r.turnMu.Lock()
	defer r.turnMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("native runtime closed")
	}
	if r.running {
		return domain.ErrSessionBusy
	}
	r.running = true
	r.acceptingSteer = options.reviewResult == nil
	options.directHuman = app.OriginOf(ctx) == "" && !options.autoReview && options.reviewResult == nil && !options.backgroundNotice
	turnCtx, cancel := context.WithCancel(r.ctx)
	if model, ok := app.LookupNativeTurnModel(ctx, r.cfg.SessionID); ok {
		turnCtx = app.WithNativeTurnModel(turnCtx, model)
	}
	r.turnCancel = cancel
	var stopRequestCancellation func() bool
	if options.reviewResult != nil {
		stopRequestCancellation = context.AfterFunc(ctx, cancel)
	}
	r.wg.Go(func() {
		r.Emit(domain.Event{Type: domain.EventTurnStarted})
		if options.onStart != nil {
			options.onStart()
		}
		result := r.runTurn(turnCtx, turn, text, images, options)
		result.AutoReview = options.autoReview
		if stopRequestCancellation != nil {
			stopRequestCancellation()
		}
		cancel()
		r.turnMu.Lock()
		r.mu.Lock()
		r.running = false
		r.turnCancel = nil
		r.mu.Unlock()
		r.reportContext(r.ctx)
		r.Emit(domain.Event{Type: domain.EventTurnEnded, Result: &result})
		r.turnMu.Unlock()
		if options.reviewResult != nil {
			options.reviewResult <- result
		} else if r.cfg.OnTurnEnd != nil {
			r.cfg.OnTurnEnd(result)
		}
	})
	return nil
}

type steered struct {
	text             string
	directHuman      bool
	backgroundResult bool
}

func (r *NativeRuntime) Steer(ctx context.Context, text string) error {
	text = app.ExpandMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, text, nil)
	return r.enqueueSteering(ctx, steered{text: text, directHuman: app.OriginOf(ctx) == ""})
}

func (r *NativeRuntime) SteerBackgroundResult(ctx context.Context, text string) error {
	return r.enqueueSteering(ctx, steered{text: text, backgroundResult: true})
}

func (r *NativeRuntime) enqueueSteering(ctx context.Context, input steered) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running || !r.acceptingSteer {
		return errors.New("native turn is not running")
	}
	if last := len(r.steering) - 1; input.backgroundResult && last >= 0 && r.steering[last].backgroundResult {
		r.steering[last].text += "\n" + input.text
	} else {
		r.steering = append(r.steering, input)
	}
	if r.steerNotify != nil {
		select {
		case r.steerNotify <- struct{}{}:
		default:
		}
	}
	return nil
}
func (r *NativeRuntime) Interrupt(context.Context) error {
	r.mu.Lock()
	if r.turnCancel != nil {
		r.turnCancel()
	}
	r.mu.Unlock()
	if r.cfg.OnInterrupt != nil {
		r.cfg.OnInterrupt()
	}
	return nil
}
func (r *NativeRuntime) StopTask(ctx context.Context, id string) error {
	if r.cfg.StopTask != nil {
		return r.cfg.StopTask(ctx, id)
	}
	return errors.New("no native subagent with this ID")
}
func (r *NativeRuntime) Respond(ctx context.Context, id domain.RequestID, answer app.RequestAnswer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ch, ok := r.answers[id]
	if !ok {
		return app.ErrRequestNotFound
	}
	delete(r.answers, id)
	ch <- answer
	return nil
}
func (r *NativeRuntime) Close() error {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		r.cancel()
		r.mu.Unlock()
		r.wg.Wait()
		r.eventMu.Lock()
		close(r.events)
		r.eventMu.Unlock()
		if r.cfg.OnClose != nil {
			r.cfg.OnClose()
		}
	})
	return nil
}
func (r *NativeRuntime) SetModel(context.Context, string, string) error {
	return app.ErrRestartRequired
}

func (r *NativeRuntime) persist() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.cfg.Repo.SaveConversation(ctx, r.cfg.Conversation)
}

func (r *NativeRuntime) noticeHookFailures(turn domain.TurnID, failures []extensions.HookFailure) {
	for _, failure := range failures {
		message := fmt.Sprintf("Hook %q failed: %v", extensions.HookName(failure.Hook), failure.Err)
		r.notice(turn, message)
	}
}

type turnCommandOutcome struct {
	handled bool
	reply   string
	err     error
}

func (r *NativeRuntime) dispatchTurnCommand(ctx context.Context, turn domain.TurnID, text *string) turnCommandOutcome {
	if r.cfg.Commands == nil || text == nil || *text == "/compact" {
		return turnCommandOutcome{}
	}
	name, args, ok := extensions.ParseSlashCommand(*text)
	if !ok {
		return turnCommandOutcome{}
	}
	registration, found := r.cfg.Commands.Lookup(name)
	if !found || registration.Handler == nil {
		return turnCommandOutcome{}
	}
	result, err := registration.Handler(ctx, extensions.CommandInput{
		SessionID: r.cfg.SessionID, TurnID: turn, Cwd: r.cfg.Cwd,
		PresetID: string(r.cfg.Preset.ID), Args: args,
	})
	if err != nil {
		message := fmt.Sprintf("Command /%s failed: %v", name, err)
		return turnCommandOutcome{handled: true, reply: message, err: errors.New(message)}
	}
	if result.Handled {
		return turnCommandOutcome{handled: true, reply: result.Reply}
	}
	if result.Prompt != "" {
		*text = result.Prompt
	}
	return turnCommandOutcome{}
}

func (r *NativeRuntime) runTurn(ctx context.Context, turn domain.TurnID, text string, images []domain.ModelImage, options nativeTurnOptions) (result domain.TurnResult) {
	model := r.modelFor(ctx).Model
	if r.cfg.ModelTurnContext != nil {
		ctx = r.cfg.ModelTurnContext(ctx, model)
	}
	if model != r.measuredModel {
		r.measuredModel = model
		r.measured, r.measuredAt, r.compactRetryAt = 0, 0, 0
	}
	r.cfg.Conversation.Busy = true
	var goalReply, goalPrompt string
	var goalCommand bool
	if options.goal != nil {
		goalReply, goalPrompt, goalCommand = r.applyGoalCommand(*options.goal)
	} else {
		goalReply, goalPrompt, goalCommand = r.goalCommand(text)
	}
	if goalCommand {
		r.notice(turn, goalReply)
		r.ReportGoal()
		text = goalPrompt
		if goalPrompt != "" {
			text += options.goalContext
		}
	}
	var command turnCommandOutcome
	if !goalCommand {
		command = r.dispatchTurnCommand(ctx, turn, &text)
	}
	// Registered before the cleanup defer so it runs after persistence and
	// result finalization, before EventTurnEnded is emitted by send.
	defer func() {
		if r.cfg.Hooks == nil {
			return
		}
		ev := extensions.TurnAfterEvent{SessionID: r.cfg.SessionID, TurnID: turn, Text: text, Result: result, Preset: r.cfg.Preset, Cwd: r.cfg.Cwd}
		r.noticeHookFailures(turn, r.cfg.Hooks.RunTurnAfter(ctx, ev))
	}()
	settled := (goalCommand && goalPrompt == "") || command.handled
	pursued := false
	r.turnDirectHuman = options.directHuman
	r.goalMutated = false
	if options.onStart == nil && !options.autoReview && options.reviewResult == nil {
		r.repeat.Reset()
	}
	var turnInstructions string
	defer func() {
		r.finishSteering(turn)
		// A goal is active only while its turn runs: any exit that left it
		// active was cut short.
		if g := r.cfg.Conversation.Goal; g.Active() {
			reason := "turn failed: " + result.Error
			if ctx.Err() != nil {
				reason = "stopped by the user"
			}
			g.Pause(reason)
			r.notice(turn, g.Progress())
			r.ReportGoal()
		}
		r.cfg.Conversation.Busy = false
		r.cfg.Conversation.LastError = result.Error
		if err := r.persist(); err != nil {
			result.IsError = true
			result.Error = err.Error()
		}
		if ctx.Err() != nil {
			result.Stopped = true
		}
		if goalCommand || pursued || r.goalMutated {
			result.Goal = &domain.GoalTurnResult{}
			if goal := r.cfg.Conversation.Goal; (pursued || r.goalMutated) && goal != nil {
				result.Goal = &domain.GoalTurnResult{Status: goal.Status, Objective: goal.Objective, Note: goal.Note}
			}
		}
	}()
	if r.cfg.Hooks != nil {
		ev := extensions.TurnBeforeEvent{SessionID: r.cfg.SessionID, TurnID: turn, Text: text, Images: images, Preset: r.cfg.Preset, Cwd: r.cfg.Cwd}
		decision, failures := r.cfg.Hooks.RunTurnBefore(ctx, ev)
		r.noticeHookFailures(turn, failures)
		if decision.Deny {
			reason := decision.Reason
			if reason == "" {
				reason = "turn blocked by hook"
			}
			r.notice(turn, reason)
			return domain.TurnResult{Text: reason}
		}
		if decision.Feedback != "" {
			r.notice(turn, decision.Feedback)
		}
		turnInstructions = decision.Instructions
	}
	if command.err != nil {
		r.notice(turn, command.reply)
		return nativeFailure(command.err)
	}
	if command.handled {
		if command.reply != "" {
			r.notice(turn, command.reply)
		}
		return domain.TurnResult{Text: command.reply}
	}
	if goalCommand && goalPrompt == "" {
		return domain.TurnResult{Text: goalReply}
	}
	if text != "/compact" && !settled {
		r.refreshProjectReferences(ctx, turn)
		r.appendContextMessage(domain.ModelMessage{Role: "user", Text: text, Images: images})
	}
	if err := r.persist(); err != nil {
		return nativeFailure(err)
	}
	if options.reviewResult != nil && !options.autoReview {
		return r.reviewHandoff(ctx, turn)
	}
	if text == "/compact" {
		reply := "Context compacted."
		if err := r.compact(ctx, manualCut(r.cfg.Conversation.Messages), ""); errors.Is(err, errNothingToCompact) {
			reply = "Nothing to compact yet."
		} else if err != nil {
			return nativeFailure(err)
		}
		r.notice(turn, reply)
		return domain.TurnResult{Text: reply}
	}
	stepLimit := nativeDefaultTurnStepLimit
	if r.cfg.Conversation.StepLimit > 0 {
		stepLimit = r.cfg.Conversation.StepLimit
	} else if r.cfg.LoadTurnStepLimit != nil {
		limit, err := r.cfg.LoadTurnStepLimit(ctx)
		if err != nil {
			return nativeFailure(fmt.Errorf("load native turn step limit: %w", err))
		}
		stepLimit = limit
	}
	if r.cfg.PrepareTools != nil {
		changed, err := r.cfg.PrepareTools(ctx)
		if len(changed) != 0 {
			invalidated := make(map[string]bool, len(changed))
			for _, name := range changed {
				invalidated[name] = true
			}
			for grant := range r.grants {
				if invalidated[grant.tool] {
					delete(r.grants, grant)
				}
			}
		}
		if err != nil && ctx.Err() == nil {
			r.notice(turn, "MCP: "+err.Error())
		}
	}
	turnImages := 0
	turnImageBytes := 0
	for step := 0; step < stepLimit; step++ {
		if err := ctx.Err(); err != nil {
			return nativeFailure(err)
		}
		r.drainSteering(turn)
		goal := r.cfg.Conversation.Goal
		pursuing := goal.Active()
		pursued = pursued || pursuing
		goal.Spend(0)
		if pursuing && r.stopAtGoalBudget(turn, goal) {
			return result
		}
		if err := r.persist(); err != nil {
			return nativeFailure(err)
		}
		if err := r.clearOldToolOutputs(ctx); err != nil {
			return nativeFailure(err)
		}
		if r.needsCompaction(ctx) {
			if err := r.autoCompact(ctx, turn); err != nil {
				return nativeFailure(err)
			}
			if pursuing && r.stopAtGoalBudget(turn, goal) {
				return result
			}
		}
		var stepInstructions string
		if r.cfg.Hooks != nil {
			profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
			tools := r.definitions()
			names := make([]string, 0, len(tools))
			for _, tool := range tools {
				names = append(names, tool.Name)
			}
			ev := extensions.StepBeforeEvent{
				SessionID: r.cfg.SessionID, TurnID: turn, Step: step, Model: profile.Model, Effort: profile.Effort,
				Tools: names, ContextTokens: r.contextTokens(ctx), Preset: r.cfg.Preset, Cwd: r.cfg.Cwd,
			}
			decision, failures := r.cfg.Hooks.RunStepBefore(ctx, ev)
			r.noticeHookFailures(turn, failures)
			if decision.Deny {
				reason := decision.Reason
				if reason == "" {
					reason = "step blocked by hook"
				}
				return nativeFailure(fmt.Errorf("step %d blocked by hook: %s", step, reason))
			}
			stepInstructions = decision.Instructions
		}
		if rem := r.todoReminder(); rem != "" {
			r.notice(turn, rem)
			r.appendContextMessage(domain.ModelMessage{Role: "user", Text: rem})
			if err := r.persist(); err != nil {
				return nativeFailure(err)
			}
		}
		before := r.cfg.Conversation.Usage
		message, usage, err := r.infer(ctx, turn, false, extensions.JoinText(turnInstructions, stepInstructions))
		budgetReached := pursuing && r.stopAtGoalBudget(turn, goal)
		r.measure(usage, len(r.cfg.Conversation.Messages))
		after := r.cfg.Conversation.Usage
		result.InputTokens += after.InputTokens - before.InputTokens
		result.OutputTokens += after.OutputTokens - before.OutputTokens
		result.CostUSD += after.CostUSD - before.CostUSD
		if budgetReached && errors.Is(err, errRetryBudget) {
			return result
		}
		if err != nil {
			result.IsError = true
			result.Error = err.Error()
			return result
		}
		r.cfg.Conversation.Usage.Last = usage
		r.appendContextMessage(message)
		// Commit an explicit unknown outcome for EVERY call before running any tool.
		// A crash never leaves a call to be blindly replayed on resume.
		outcome := "Execution interrupted or not started; outcome unknown. Inspect state before retrying."
		if budgetReached {
			outcome = "Tool not run: goal token budget reached."
			result.Text = message.Text
		}
		for _, call := range message.ToolCalls {
			r.appendContextMessage(domain.ModelMessage{Role: "tool", CallID: call.ID, Text: outcome})
		}
		if err = r.persist(); err != nil {
			return nativeFailure(err)
		}
		if r.cfg.Hooks != nil {
			profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
			callNames := make([]string, 0, len(message.ToolCalls))
			for _, call := range message.ToolCalls {
				callNames = append(callNames, call.Name)
			}
			ev := extensions.StepAfterEvent{
				SessionID: r.cfg.SessionID, TurnID: turn, Step: step, Model: profile.Model, Effort: profile.Effort,
				Text: message.Text, Usage: usage, ToolCalls: callNames, Preset: r.cfg.Preset, Cwd: r.cfg.Cwd,
			}
			r.noticeHookFailures(turn, r.cfg.Hooks.RunStepAfter(ctx, ev))
		}
		if budgetReached {
			return result
		}
		if len(message.ToolCalls) == 0 {
			result.Text = message.Text
			if r.cfg.Conversation.Goal.Active() {
				if r.drainSteering(turn) {
					continue
				}
				next := r.pursueGoal(ctx, turn, message.Text)
				if next != "" {
					r.appendContextMessage(domain.ModelMessage{Role: "user", Text: next})
					step = -1 // Each continuation gets its own step allowance.
					continue
				}
			}
			if r.cfg.Conversation.Parent != "" {
				if r.drainSteering(turn) {
					continue
				}
				if reminder := r.unfinishedWorkReminder(); reminder != "" {
					r.appendContextMessage(domain.ModelMessage{Role: "user", Text: reminder})
					continue
				}
			}
			if r.drainOrFinishSteering(turn) {
				continue
			}
			return result
		}
		r.reportContext(ctx)
		var batchImages []domain.ModelImage
		var batchImagePaths []string
		var repeatReminder string
		renewBudget := false
		for i, call := range message.ToolCalls {
			if err = ctx.Err(); err != nil {
				return nativeFailure(err)
			}
			started := time.Now()
			output, img, toolErr := r.executeTurnToolStep(ctx, turn, step, call, options)
			if r.cfg.Conversation.Parent != "" && (call.Name == jobWaitTool.Name || call.Name == "wait_agent") && toolErr == nil && time.Since(started) >= time.Second {
				renewBudget = true
			}
			if rem := r.repeat.Observe(call, toolErr); rem != "" {
				repeatReminder = rem
			}
			if toolErr == nil && img.URL != "" {
				imgBytes := len(img.URL) * 3 / 4
				switch {
				case turnImages >= maxTurnToolImages:
					toolErr = errors.New("too many images in one turn")
				case turnImageBytes+imgBytes > maxTurnToolImageBytes:
					toolErr = errors.New("turn image size limit exceeded")
				default:
					turnImages++
					turnImageBytes += imgBytes
					batchImages = append(batchImages, img)
					batchImagePaths = append(batchImagePaths, imageLabelForCall(call))
				}
			}
			if toolErr != nil {
				failure := "Tool error: " + toolErr.Error()
				if output != "" {
					failure += "\n" + output
				}
				output = failure
			}
			start := len(r.cfg.Conversation.Messages) - len(message.ToolCalls)
			r.cfg.Conversation.Messages[start+i].Text = output
			if err = r.persist(); err != nil {
				return nativeFailure(err)
			}
			if pursuing && call.Name == contextCompactTool.Name && r.stopAtGoalBudget(turn, goal) {
				return result
			}
		}
		if len(batchImages) > 0 {
			r.appendContextMessage(domain.ModelMessage{
				Role:   "user",
				Text:   "Image from read_image: " + strings.Join(batchImagePaths, ", "),
				Images: batchImages,
			})
			if err = r.persist(); err != nil {
				return nativeFailure(err)
			}
		}
		if repeatReminder != "" {
			r.notice(turn, repeatReminder)
			r.appendContextMessage(domain.ModelMessage{Role: "user", Text: repeatReminder})
			if err = r.persist(); err != nil {
				return nativeFailure(err)
			}
		}
		if renewBudget {
			step = -1
		}
	}
	return nativeFailure(fmt.Errorf("native turn reached the %d-step limit; send a message to continue", stepLimit))
}

func (r *NativeRuntime) unfinishedWorkReminder() string {
	var jobs []domain.Job
	if r.cfg.Jobs != nil {
		jobs = r.cfg.Jobs.List(r.cfg.SessionID)
	}
	var list strings.Builder
	active := 0
	for _, job := range jobs {
		if job.Terminal() {
			continue
		}
		active++
		elapsed := max(time.Duration(0), time.Since(job.StartedAt)).Round(time.Second)
		fmt.Fprintf(&list, "- job %s [%s], running for %s\n", job.ID, job.Status, elapsed)
	}
	r.backgroundMu.Lock()
	background := r.background
	agents := make([]backgroundAgent, 0, len(r.backgroundAgents))
	for agent := range r.backgroundAgents {
		agents = append(agents, *agent)
	}
	r.backgroundMu.Unlock()
	if active == 0 && background == 0 {
		return ""
	}
	for _, agent := range agents {
		elapsed := max(time.Duration(0), time.Since(agent.started)).Round(time.Second)
		fmt.Fprintf(&list, "- agent %s, running for %s\n", agent.id, elapsed)
	}
	if background > active+len(agents) {
		fmt.Fprintf(&list, "- %d other background task(s) or pending result(s); inspect list_agents and job_list\n", background-active-len(agents))
	}
	return "<system-reminder>\nYour delegated task cannot finish while background work is unfinished or its result is pending.\n" + list.String() + "Do something with the work, or wait for completion using job_wait for jobs and wait_agent for child agents. Waiting has a timeout and does not stop the work. Do not claim completion while work remains.\n</system-reminder>"
}

func (r *NativeRuntime) executeTurnTool(ctx context.Context, turn domain.TurnID, call domain.ModelToolCall, options nativeTurnOptions) (string, error) {
	output, _, err := r.executeToolWithImage(ctx, turn, 0, call, options.reviewReadOnly, options.autoReview)
	return output, err
}

func (r *NativeRuntime) executeTurnToolStep(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, options nativeTurnOptions) (string, domain.ModelImage, error) {
	return r.executeToolWithImage(ctx, turn, step, call, options.reviewReadOnly, options.autoReview)
}

func imageLabelForCall(call domain.ModelToolCall) string {
	var args struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(call.Arguments, &args) == nil && args.Path != "" {
		return args.Path
	}
	return call.Name
}
func nativeFailure(err error) domain.TurnResult {
	return domain.TurnResult{IsError: true, Error: err.Error()}
}
func (r *NativeRuntime) drainSteering(turn domain.TurnID) bool {
	r.mu.Lock()
	texts := r.steering
	r.steering = nil
	select {
	case <-r.steerNotify:
	default:
	}
	r.mu.Unlock()
	r.absorb(turn, texts)
	return len(texts) > 0
}
func (r *NativeRuntime) finishSteering(turn domain.TurnID) {
	r.mu.Lock()
	r.acceptingSteer = false
	texts := r.steering
	r.steering = nil
	select {
	case <-r.steerNotify:
	default:
	}
	r.mu.Unlock()
	r.absorb(turn, texts)
}
func (r *NativeRuntime) drainOrFinishSteering(turn domain.TurnID) bool {
	r.mu.Lock()
	texts := r.steering
	r.steering = nil
	select {
	case <-r.steerNotify:
	default:
	}
	if len(texts) == 0 {
		r.acceptingSteer = false
	}
	r.mu.Unlock()
	r.absorb(turn, texts)
	return len(texts) > 0
}
func (r *NativeRuntime) infer(ctx context.Context, turn domain.TurnID, handoff bool, extraInstructions string) (domain.ModelMessage, domain.ModelUsage, error) {
	instructions := r.cfg.Instructions
	if extraInstructions != "" {
		instructions = extensions.JoinText(instructions, extraInstructions)
	}
	name := ""
	var tools []domain.ModelTool
	if handoff {
		instructions, name = reviewHandoffInstructions, "review_handoff"
	} else {
		tools = r.definitions()
	}
	id := domain.ItemID(rand.Text())
	reasoningID := domain.ItemID(rand.Text())
	start := func() {
		r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: id, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming, Name: name}})
	}
	start()
	reasoningStarted := false
	profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
	res, err := r.stream(ctx, domain.ModelRequest{Model: profile.Model, Effort: profile.Effort, SessionID: r.cfg.SessionID, Instructions: instructions, Messages: r.messagesWithProjectReferences(), Tools: tools}, func(delta domain.ModelDelta) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if delta.Retry != nil {
			start()
			if reasoningStarted {
				r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: reasoningID, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemReasoning, Status: domain.ItemCompleted}})
				reasoningStarted = false
			}
		}
		if delta.Text != "" {
			r.Emit(domain.Event{Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: id, Text: delta.Text}})
		}
		if delta.Reasoning != "" {
			if !reasoningStarted {
				reasoningStarted = true
				r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: reasoningID, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemReasoning, Status: domain.ItemStreaming}})
			}
			r.Emit(domain.Event{Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: reasoningID, Text: delta.Reasoning}})
		}
		return nil
	})
	if err != nil {
		return domain.ModelMessage{}, res.Usage, err
	}
	res.Message.Role = "assistant"
	r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: id, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Name: name, Text: res.Message.Text}})
	if reasoningStarted {
		r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: reasoningID, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemReasoning, Status: domain.ItemCompleted, Text: res.Message.Reasoning}})
	}
	return res.Message, res.Usage, nil
}
func (r *NativeRuntime) execute(ctx context.Context, turn domain.TurnID, call domain.ModelToolCall, reviewReadOnly bool) (output string, err error) {
	return r.executeTool(ctx, turn, 0, call, reviewReadOnly, false)
}

func (r *NativeRuntime) applyToolAfter(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, output string, toolErr error) (string, error) {
	if r.cfg.Hooks == nil {
		return output, toolErr
	}
	var exitCode *int
	if call.Name == "bash" {
		var exit interface{ ExitCode() int }
		if errors.As(toolErr, &exit) {
			code := exit.ExitCode()
			exitCode = &code
		} else if toolErr == nil {
			code := 0
			exitCode = &code
		}
	}
	ev := &extensions.ToolAfterEvent{
		SessionID: r.cfg.SessionID, TurnID: turn, Step: step, Preset: r.cfg.Preset, Cwd: r.cfg.Cwd,
		Call: app.CloneToolCall(call), Output: output, ExitCode: exitCode,
	}
	if toolErr != nil {
		ev.Error = toolErr.Error()
	}
	decision, failures := r.cfg.Hooks.RunToolAfter(ctx, ev)
	r.noticeHookFailures(turn, failures)
	if decision.Output != nil {
		output = *decision.Output
	}
	if decision.Feedback != "" {
		output = extensions.JoinText(output, decision.Feedback)
	}
	return output, toolErr
}

func (r *NativeRuntime) executeTool(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, reviewReadOnly, autoReview bool) (string, error) {
	output, _, err := r.executeToolWithImage(ctx, turn, step, call, reviewReadOnly, autoReview)
	return output, err
}

func (r *NativeRuntime) executeToolWithImage(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, reviewReadOnly, autoReview bool) (output string, image domain.ModelImage, err error) {
	known := false
	for _, tool := range r.definitions() {
		if tool.Name == call.Name {
			known = true
			break
		}
	}
	emitItem := func(c domain.ModelToolCall) *domain.Item {
		item := domain.Item{ID: domain.ItemID(rand.Text()), SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemToolCall, Status: domain.ItemStreaming, Name: c.Name, Input: append([]byte(nil), c.Arguments...)}
		if c.Name == "bash" {
			item.Kind = domain.ItemCommand
		}
		r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &item})
		return &item
	}
	finishItem := func(item *domain.Item, output string, err error) {
		done := *item
		done.Status = domain.ItemCompleted
		done.Text = output
		if done.Kind == domain.ItemCommand {
			var exit interface{ ExitCode() int }
			if errors.As(err, &exit) {
				code := exit.ExitCode()
				done.ExitCode = &code
			} else if err == nil {
				code := 0
				done.ExitCode = &code
			}
		}
		if err != nil {
			done.Status = domain.ItemFailed
			if done.ExitCode == nil {
				done.Text = err.Error()
				if output != "" {
					done.Text += "\n" + output
				}
			}
		}
		r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &done})
	}
	if !known {
		toolErr := fmt.Errorf("unknown tool %q", call.Name)
		item := emitItem(call)
		finishItem(item, "", toolErr)
		return "", domain.ModelImage{}, toolErr
	}
	if r.cfg.Hooks != nil {
		ev := &extensions.ToolBeforeEvent{
			SessionID: r.cfg.SessionID, TurnID: turn, Step: step, Preset: r.cfg.Preset, Cwd: r.cfg.Cwd,
			Call: app.CloneToolCall(call),
		}
		decision, failures := r.cfg.Hooks.RunToolBefore(ctx, ev)
		r.noticeHookFailures(turn, failures)
		// Hooks may only rewrite arguments: the tool name and id stay under
		// runtime policy and permission checks.
		call.Arguments = append(call.Arguments[:0:0], ev.Call.Arguments...)
		if decision.Deny {
			reason := decision.Reason
			if reason == "" {
				reason = "tool call blocked by hook"
			}
			toolErr := fmt.Errorf("tool call %s denied: %s", call.Name, reason)
			item := emitItem(call)
			finishItem(item, "", toolErr)
			return "", domain.ModelImage{}, toolErr
		}
	}
	if autoReview {
		switch call.Name {
		case "spawn_agent", "wait_agent", "send_agent", "stop_agent", "list_agents", "session_send_message",
			workflowTool.Name, "team_task_create", "team_task_list", "team_task_get", "team_task_update":
			return "", domain.ModelImage{}, errors.New("complete the auto-review turn in the current session")
		}
		if reviewReadOnly && call.Name != "bash" {
			if call.Name == planTool.Name || call.Name == "ask_user" || r.cfg.Tools.NeedsApproval(call) {
				return "", domain.ModelImage{}, errors.New("tool blocked in read-only review")
			}
		}
	}
	if call.Name == planTool.Name {
		output, err = r.updatePlan(turn, call)
		output, err = r.applyToolAfter(ctx, turn, step, call, output, err)
		return output, domain.ModelImage{}, err
	}
	item := emitItem(call)
	defer func() {
		finishItem(item, output, err)
	}()
	if call.Name == "ask_user" {
		output, err = r.question(ctx, turn, item.ID, call)
		output, err = r.applyToolAfter(ctx, turn, step, call, output, err)
		return output, domain.ModelImage{}, err
	}
	if call.Name == renderPageTool.Name {
		output, err = r.executeRenderPage(ctx, turn, item.ID, call)
		output, err = r.applyToolAfter(ctx, turn, step, call, output, err)
		return output, domain.ModelImage{}, err
	}
	effect, err := r.checkPermissionRule(ctx, call)
	if err != nil {
		return "", domain.ModelImage{}, err
	}
	needsApproval := r.cfg.Tools.NeedsApproval(call)
	switch call.Name {
	case contextStatusTool.Name, contextCompactTool.Name, todoTool.Name, getGoalTool.Name, scheduleListTool.Name, scheduleViewTool.Name,
		jobOutputTool.Name, jobWaitTool.Name, jobListTool.Name, jobKillTool.Name, jobNotifyTool.Name, workflowTool.Name:
		needsApproval = false
	case createGoalTool.Name, updateGoalTool.Name, scheduleCreateTool.Name, scheduleEditTool.Name:
		needsApproval = true
	}
	execute := func(ctx context.Context, c domain.ModelToolCall) (string, domain.ModelImage, error) {
		execCtx := ctx
		var cancel context.CancelFunc
		var timeout time.Duration
		switch c.Name {
		case contextStatusTool.Name, todoTool.Name, getGoalTool.Name, createGoalTool.Name, updateGoalTool.Name,
			scheduleListTool.Name, scheduleViewTool.Name, scheduleCreateTool.Name, scheduleEditTool.Name,
			jobListTool.Name, jobKillTool.Name, jobNotifyTool.Name:
			timeout = 30 * time.Second
		default:
			if tp, ok := r.cfg.Tools.(app.NativeToolTimeouts); ok {
				timeout = tp.ToolTimeout(c)
			}
		}
		if timeout > 0 {
			execCtx, cancel = context.WithTimeoutCause(ctx, timeout, errToolTimeout)
			defer cancel()
		}
		var out string
		var img domain.ModelImage
		var execErr error
		switch {
		case c.Name == contextStatusTool.Name || c.Name == contextCompactTool.Name:
			out, execErr = r.executeContextTool(execCtx, c)
		case c.Name == todoTool.Name:
			out, execErr = r.updateTodos(execCtx, c)
		case c.Name == getGoalTool.Name || c.Name == createGoalTool.Name || c.Name == updateGoalTool.Name:
			out, execErr = r.executeGoalTool(execCtx, c)
		case c.Name == scheduleListTool.Name || c.Name == scheduleViewTool.Name || c.Name == scheduleCreateTool.Name || c.Name == scheduleEditTool.Name:
			out, execErr = r.executeScheduleTool(execCtx, c)
		case c.Name == jobOutputTool.Name || c.Name == jobWaitTool.Name || c.Name == jobListTool.Name || c.Name == jobKillTool.Name || c.Name == jobNotifyTool.Name:
			out, execErr = r.executeJobTool(execCtx, c)
		case c.Name == workflowTool.Name:
			out, execErr = r.executeWorkflowTool(execCtx, turn, step, c, reviewReadOnly)
		case func() bool { _, ok := r.cfg.Tools.(app.NativeImageExecutor); return ok && c.Name == "read_image" }():
			out, img, execErr = r.cfg.Tools.(app.NativeImageExecutor).ExecuteImage(execCtx, c)
		default:
			out, execErr = r.cfg.Tools.Execute(execCtx, c)
		}
		if timeout > 0 && errors.Is(context.Cause(execCtx), errToolTimeout) && ctx.Err() == nil {
			return out, domain.ModelImage{}, nativeToolTimeoutError{after: timeout}
		}
		return out, img, execErr
	}
	if reviewReadOnly || r.cfg.PermissionMode == "read-only" {
		switch {
		case call.Name == "bash" && r.cfg.ReadOnlyShell != nil:
			execute = func(ctx context.Context, c domain.ModelToolCall) (string, domain.ModelImage, error) {
				out, execErr := r.cfg.ReadOnlyShell(ctx, c)
				return out, domain.ModelImage{}, execErr
			}
			needsApproval = false
		case (call.Name == "bash" || needsApproval) && reviewReadOnly:
			err = errors.New("tool blocked in read-only review")
			return "", domain.ModelImage{}, err
		case call.Name == "bash" || needsApproval:
			err = errors.New("tool blocked in read-only mode")
			return "", domain.ModelImage{}, err
		}
	}
	var safetyReason string
	var safetyHost string
	if !reviewReadOnly && r.cfg.PermissionMode == "safety-net" {
		verdict := r.evaluateSafetyNet(call, needsApproval)
		needsApproval = verdict.needsApproval
		safetyReason = verdict.reason
		safetyHost = verdict.approvedHost
	}
	if (needsApproval && effect != domain.NativePermissionAllow || effect == domain.NativePermissionAsk) && r.cfg.PermissionMode != "full-access" {
		grant, valid := permissionGrant(call)
		if valid && r.grants[grant] {
			output, image, err = execute(ctx, call)
			output, err = r.applyToolAfter(ctx, turn, step, call, output, err)
			return output, image, err
		}
		answer, askErr := r.askWithReason(ctx, turn, item.ID, call, safetyReason)
		if askErr != nil {
			err = askErr
			return "", domain.ModelImage{}, err
		}
		if !answer.Allow {
			err = fmt.Errorf("permission denied: %s", answer.Message)
			return "", domain.ModelImage{}, err
		}
		if _, err := r.checkPermissionRule(ctx, call); err != nil {
			return "", domain.ModelImage{}, err
		}
		if safetyHost != "" {
			r.mu.Lock()
			r.approvedHosts[safetyHost] = true
			r.mu.Unlock()
		}
		if answer.AllowForSession && valid {
			r.grants[grant] = true
		}
	}
	output, image, err = execute(ctx, call)
	output, err = r.applyToolAfter(ctx, turn, step, call, output, err)
	return output, image, err
}

func (r *NativeRuntime) checkPermissionRule(ctx context.Context, call domain.ModelToolCall) (domain.NativePermissionEffect, error) {
	if r.cfg.PermissionRule == nil {
		return "", nil
	}
	effect, err := r.cfg.PermissionRule(ctx, call)
	if err != nil {
		return "", fmt.Errorf("could not check Native permission rules: %w", err)
	}
	if effect == domain.NativePermissionDeny {
		return effect, errors.New("tool blocked by Native permission rule")
	}
	return effect, nil
}

func permissionGrant(call domain.ModelToolCall) (nativeGrant, bool) {
	var args bytes.Buffer
	if err := json.Compact(&args, call.Arguments); err != nil {
		return nativeGrant{}, false
	}
	return nativeGrant{tool: call.Name, args: args.String()}, true
}

func (r *NativeRuntime) askWithReason(ctx context.Context, turn domain.TurnID, item domain.ItemID, call domain.ModelToolCall, reason string) (app.RequestAnswer, error) {
	id := domain.RequestID(rand.Text())
	body := map[string]any{"toolName": call.Name, "input": call.Arguments}
	if reason != "" {
		body["reason"] = reason
		body["safetyNetReason"] = reason
	}
	payload, _ := json.Marshal(body)
	req := domain.Request{ID: id, SessionID: r.cfg.SessionID, TurnID: turn, ItemID: item, Kind: domain.RequestPermission, Title: "Allow " + call.Name, Prompt: "Session approval applies only to this tool with the same arguments.", Payload: payload, State: domain.RequestPending}
	return r.waitRequest(ctx, req)
}
func (r *NativeRuntime) waitRequest(ctx context.Context, req domain.Request) (app.RequestAnswer, error) {
	id := req.ID
	ch := make(chan app.RequestAnswer, 1)
	r.mu.Lock()
	r.answers[id] = ch
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.answers, id); r.mu.Unlock() }()
	r.Emit(domain.Event{Type: domain.EventRequestOpened, Request: &req})
	select {
	case <-ctx.Done():
		stale := req
		stale.State = domain.RequestStale
		r.Emit(domain.Event{Type: domain.EventRequestResolved, Request: &stale})
		return app.RequestAnswer{}, ctx.Err()
	case answer := <-ch:
		resolved := req
		resolved.State = domain.RequestResolved
		resolved.Answer, _ = json.Marshal(answer)
		r.Emit(domain.Event{Type: domain.EventRequestResolved, Request: &resolved})
		return answer, nil
	}
}

var _ app.AgentRuntime = (*NativeRuntime)(nil)

var askUserTool = domain.ModelTool{Name: "ask_user", Description: "Ask the user a question and wait for their answer.", Parameters: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string"},"options":{"type":"array","items":{"type":"string"}}},"required":["question"],"additionalProperties":false}`)}

var renderPageTool = domain.ModelTool{
	Name:        "render_page",
	Description: "Render a sandboxed interactive HTML or form card in the chat. Set wait_for_response=true to pause until the owner submits structured JSON via window.chamber.submit(payload) or dismisses the page.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"kind":{"type":"string","enum":["html","form"]},"body":{"type":"string","description":"Self-contained HTML snippet (<= 128 KiB). Call window.chamber.submit(payload) to return JSON when wait_for_response is true."},"schema":{"type":"object","description":"Optional JSON schema describing the expected response payload."},"wait_for_response":{"type":"boolean"}},"required":["title","kind","body"],"additionalProperties":false}`),
}

func (r *NativeRuntime) executeRenderPage(ctx context.Context, turn domain.TurnID, item domain.ItemID, call domain.ModelToolCall) (string, error) {
	if r.cfg.AgentPages == nil {
		return "", errors.New("render_page is unavailable")
	}
	var args struct {
		Title           string          `json:"title"`
		Kind            string          `json:"kind"`
		Body            string          `json:"body"`
		Schema          json.RawMessage `json:"schema"`
		WaitForResponse bool            `json:"wait_for_response"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", fmt.Errorf("invalid render_page arguments: %w", err)
	}
	var reqID domain.RequestID
	if args.WaitForResponse {
		reqID = domain.RequestID(rand.Text())
	}
	page, err := r.cfg.AgentPages.Create(ctx, domain.AgentPage{
		SessionID:       r.cfg.SessionID,
		TurnID:          turn,
		RequestID:       reqID,
		Title:           args.Title,
		Kind:            domain.AgentPageKind(args.Kind),
		Body:            args.Body,
		Schema:          args.Schema,
		WaitForResponse: args.WaitForResponse,
	})
	if err != nil {
		return "", err
	}
	if !args.WaitForResponse {
		out, _ := json.Marshal(map[string]any{
			"pageId": page.ID,
			"title":  page.Title,
			"kind":   page.Kind,
			"status": page.Status,
		})
		return string(out), nil
	}
	payload, _ := json.Marshal(map[string]any{
		"pageId":          page.ID,
		"title":           page.Title,
		"kind":            page.Kind,
		"body":            page.Body,
		"schema":          page.Schema,
		"waitForResponse": true,
	})
	req := domain.Request{
		ID:        reqID,
		SessionID: r.cfg.SessionID,
		TurnID:    turn,
		ItemID:    item,
		Kind:      domain.RequestPage,
		Title:     page.Title,
		Prompt:    "Complete or dismiss this interactive page.",
		Payload:   payload,
		State:     domain.RequestPending,
	}
	answer, err := r.waitRequest(ctx, req)
	if err != nil {
		return "", err
	}
	if !answer.Allow {
		out, _ := json.Marshal(map[string]any{
			"pageId": page.ID,
			"status": domain.AgentPageDismissed,
		})
		return string(out), nil
	}
	resp := answer.Content
	if len(resp) == 0 {
		resp = json.RawMessage(`{}`)
	}
	out, _ := json.Marshal(map[string]any{
		"pageId":   page.ID,
		"status":   domain.AgentPageSubmitted,
		"response": resp,
	})
	return string(out), nil
}

func (r *NativeRuntime) definitions() []domain.ModelTool {
	tools := append([]domain.ModelTool(nil), r.cfg.Tools.Definitions()...)
	if r.cfg.ToolPolicy.Allows("update_plan") {
		tools = append(tools, planTool)
	}
	if r.cfg.ToolPolicy.Allows("ask_user") {
		tools = append(tools, askUserTool)
	}
	if r.cfg.AgentPages != nil && r.cfg.ToolPolicy.Allows(renderPageTool.Name) {
		tools = append(tools, renderPageTool)
	}
	if r.cfg.ToolPolicy.Allows(todoTool.Name) {
		tools = append(tools, todoTool)
	}
	if r.cfg.ToolPolicy.Allows(contextStatusTool.Name) {
		tools = append(tools, contextStatusTool)
	}
	if r.cfg.ToolPolicy.Allows(contextCompactTool.Name) {
		tools = append(tools, contextCompactTool)
	}
	if r.isRootAgent() {
		if r.cfg.ToolPolicy.Allows(getGoalTool.Name) {
			tools = append(tools, getGoalTool)
		}
		if r.cfg.ToolPolicy.Allows(createGoalTool.Name) {
			tools = append(tools, createGoalTool)
		}
		if r.cfg.ToolPolicy.Allows(updateGoalTool.Name) {
			tools = append(tools, updateGoalTool)
		}
		if r.cfg.Schedules != nil {
			if r.cfg.ToolPolicy.Allows(scheduleListTool.Name) {
				tools = append(tools, scheduleListTool)
			}
			if r.cfg.ToolPolicy.Allows(scheduleViewTool.Name) {
				tools = append(tools, scheduleViewTool)
			}
			if r.cfg.ToolPolicy.Allows(scheduleCreateTool.Name) {
				tools = append(tools, scheduleCreateTool)
			}
			if r.cfg.ToolPolicy.Allows(scheduleEditTool.Name) {
				tools = append(tools, scheduleEditTool)
			}
		}
		if r.cfg.WorkflowAgents != nil && r.cfg.ToolPolicy.Allows(workflowTool.Name) {
			tools = append(tools, workflowTool)
		}
	}
	if r.cfg.Jobs != nil {
		if r.cfg.ToolPolicy.Allows(jobOutputTool.Name) {
			tools = append(tools, jobOutputTool)
		}
		if r.cfg.ToolPolicy.Allows(jobWaitTool.Name) {
			tools = append(tools, jobWaitTool)
		}
		if r.cfg.ToolPolicy.Allows(jobListTool.Name) {
			tools = append(tools, jobListTool)
		}
		if r.cfg.ToolPolicy.Allows(jobNotifyTool.Name) {
			tools = append(tools, jobNotifyTool)
		}
		if r.cfg.ToolPolicy.Allows(jobKillTool.Name) {
			tools = append(tools, jobKillTool)
		}
	}
	return tools
}
func (r *NativeRuntime) question(ctx context.Context, turn domain.TurnID, item domain.ItemID, call domain.ModelToolCall) (string, error) {
	var input struct {
		Question string   `json:"question"`
		Options  []string `json:"options"`
	}
	if json.Unmarshal(call.Arguments, &input) != nil || input.Question == "" || len(input.Options) > 20 {
		return "", errors.New("invalid question")
	}
	options := make([]map[string]string, 0, len(input.Options))
	for _, option := range input.Options {
		options = append(options, map[string]string{"label": option})
	}
	payload, _ := json.Marshal(map[string]any{"toolName": "ask_user", "input": map[string]any{"questions": []any{map[string]any{"question": input.Question, "header": "Question", "options": options}}}})
	answer, err := r.waitRequest(ctx, domain.Request{ID: domain.RequestID(rand.Text()), SessionID: r.cfg.SessionID, TurnID: turn, ItemID: item, Kind: domain.RequestQuestion, Title: input.Question, Payload: payload, State: domain.RequestPending})
	if err != nil {
		return "", err
	}
	if !answer.Allow {
		return "User skipped the question: " + answer.Message, nil
	}
	raw, _ := json.Marshal(answer.Answers)
	return string(raw), nil
}

func (r *NativeRuntime) modelFor(ctx context.Context) app.NativeTurnModel {
	return app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
}

func (r *NativeRuntime) messagesForModel(messages []domain.ModelMessage, model string) []domain.ModelMessage {
	return app.MessagesForModel(messages, r.cfg.Conversation.Model, model)
}
