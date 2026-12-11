package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrConversationNotFound = errors.New("native conversation not found")

type ConversationRepo interface {
	LoadConversation(context.Context, string) (domain.Conversation, error)
	SaveConversation(context.Context, domain.Conversation) error
}

type NativeTools interface {
	Definitions() []domain.ModelTool
	NeedsApproval(domain.ModelToolCall) bool
	Execute(context.Context, domain.ModelToolCall) (string, error)
}

type NativeReadOnlyShell func(context.Context, domain.ModelToolCall) (string, error)

type NativeRuntimeConfig struct {
	SessionID         domain.SessionID
	Conversation      domain.Conversation
	Model             ModelClient
	Tools             NativeTools
	PrepareTools      func(context.Context) ([]string, error)
	ReadOnlyShell     NativeReadOnlyShell
	Repo              ConversationRepo
	Instructions      string
	ContextWindow     int
	LoadTurnStepLimit func(context.Context) (int, error)
	LoadImages        func(context.Context, []Image) ([]domain.ModelImage, error)
	LoadWorkspaceFile func(context.Context, string, int) (string, error)
	LoadProjectPins   func(context.Context) ([]domain.ProjectEntry, error)
	OfficeDir         string
	PermissionMode    string
	PermissionRule    func(context.Context, domain.ModelToolCall) (domain.NativePermissionEffect, error)
	StopTask          func(context.Context, string) error
	OnClose           func()
	OnInterrupt       func()
	// GoalAuditor names the model that audits goal progress; empty means
	// the conversation's own model.
	GoalAuditor string
	// OnTurnEnd runs after a turn's result is durable and announced.
	OnTurnEnd func(domain.TurnResult)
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
	running           bool
	acceptingSteer    bool
	closed            bool
	turnCancel        context.CancelFunc
	steering          []steered
	answers           map[domain.RequestID]chan RequestAnswer
	grants            map[nativeGrant]bool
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
	return &NativeRuntime{cfg: cfg, events: make(chan domain.Event, 128), ctx: ctx, cancel: cancel, answers: map[domain.RequestID]chan RequestAnswer{}, grants: map[nativeGrant]bool{}}
}
func (r *NativeRuntime) Running() bool               { r.mu.Lock(); defer r.mu.Unlock(); return r.running }
func (r *NativeRuntime) SessionID() domain.SessionID { return r.cfg.SessionID }
func (r *NativeRuntime) SelectedSettings() (string, string, string) {
	return r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.PermissionMode
}
func (r *NativeRuntime) NativeID() string            { return r.cfg.Conversation.ID }
func (r *NativeRuntime) Events() <-chan domain.Event { return r.events }
func (r *NativeRuntime) DelegateNative(ctx context.Context, input NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	delegator, ok := r.cfg.Tools.(nativeDelegationRuntime)
	if !ok {
		return domain.SessionSnapshot{}, ErrNativeDelegationUnavailable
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
	return r.send(ctx, turn, r.messageWithAttachments(ctx, text, nil), nil, nativeTurnOptions{})
}
func (r *NativeRuntime) SendImages(ctx context.Context, turn domain.TurnID, text string, images []Image) error {
	loaded, err := r.loadTurnImages(ctx, images)
	if err != nil {
		return err
	}
	return r.send(ctx, turn, r.messageWithAttachments(ctx, text, images), loaded, nativeTurnOptions{})
}

func (r *NativeRuntime) loadTurnImages(ctx context.Context, images []Image) ([]domain.ModelImage, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if r.cfg.LoadImages == nil {
		return nil, ErrImagesUnsupported
	}
	return r.cfg.LoadImages(ctx, images)
}

func (r *NativeRuntime) SendGoal(ctx context.Context, turn domain.TurnID, command GoalCommand, images []Image) error {
	loaded, err := r.loadTurnImages(ctx, images)
	if err != nil {
		return err
	}
	var attachmentContext string
	if command.Kind == "set" && !command.savedPlan && (command.draft != "" || localTextMarker.MatchString(command.Objective) || officeAttachmentMarker.MatchString(command.Objective)) {
		draft := command.draft
		if draft == "" {
			draft = command.Objective
		}
		command.Objective, attachmentContext = r.splitMessageAttachments(ctx, draft, images)
	} else {
		command.Objective = nativeImageReferences(command.Objective, images)
	}
	if command.Kind == "set" && command.extraOffice != "" {
		office, _ := r.splitMessageAttachments(ctx, command.extraOffice, nil)
		attachmentContext += office
	}
	return r.send(ctx, turn, "", loaded, nativeTurnOptions{goal: &command, goalContext: attachmentContext})
}

// SendBackgroundResult keeps the child counted until the new parent turn is
// visible on the same event stream.
func (r *NativeRuntime) SendBackgroundResult(ctx context.Context, turn domain.TurnID, text string, delivered func()) error {
	return r.send(ctx, turn, text, nil, nativeTurnOptions{onStart: delivered})
}

func (r *NativeRuntime) TrackBackgroundTask() func() {
	r.changeBackgroundCount(1)
	return sync.OnceFunc(func() { r.changeBackgroundCount(-1) })
}

func (r *NativeRuntime) changeBackgroundCount(delta int) {
	r.backgroundMu.Lock()
	defer r.backgroundMu.Unlock()
	r.background += delta
	count := r.background
	r.Emit(domain.Event{Type: domain.EventBackgroundWork, BackgroundCount: &count})
}

type nativeTurnOptions struct {
	onStart        func()
	goal           *GoalCommand
	goalContext    string
	reviewResult   chan<- domain.TurnResult
	autoReview     bool
	reviewReadOnly bool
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
	turnCtx, cancel := context.WithCancel(r.ctx)
	if model, ok := ctx.Value(nativeTurnModelKey{}).(nativeTurnModel); ok && model.session == r.cfg.SessionID {
		turnCtx = context.WithValue(turnCtx, nativeTurnModelKey{}, model)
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

// steered is input queued for the running turn. Notice, when set, is what
// the transcript shows for input the user did not type.
type steered struct{ text, notice string }

func (r *NativeRuntime) Steer(ctx context.Context, text string) error {
	return r.SteerWithNotice(ctx, r.messageWithAttachments(ctx, text, nil), "")
}

// SteerWithNotice queues input the runtime's owner produced, such as a
// background agent's result, and shows notice in its place.
func (r *NativeRuntime) SteerWithNotice(ctx context.Context, text, notice string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running || !r.acceptingSteer {
		return errors.New("native turn is not running")
	}
	r.steering = append(r.steering, steered{text, notice})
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
func (r *NativeRuntime) Respond(ctx context.Context, id domain.RequestID, answer RequestAnswer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ch, ok := r.answers[id]
	if !ok {
		return ErrRequestNotFound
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
func (r *NativeRuntime) SetModel(context.Context, string, string) error { return ErrRestartRequired }

func (r *NativeRuntime) persist() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.cfg.Repo.SaveConversation(ctx, r.cfg.Conversation)
}
func (r *NativeRuntime) runTurn(ctx context.Context, turn domain.TurnID, text string, images []domain.ModelImage, options nativeTurnOptions) (result domain.TurnResult) {
	if model := r.modelFor(ctx).model; model != r.measuredModel {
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
	settled := goalCommand && goalPrompt == ""
	pursued := false
	if text != "/compact" && !settled {
		r.refreshProjectReferences(ctx, turn)
		r.appendContextMessage(domain.ModelMessage{Role: "user", Text: text, Images: images})
	}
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
		if goalCommand || pursued {
			result.Goal = &domain.GoalTurnResult{}
			if goal := r.cfg.Conversation.Goal; pursued && goal != nil {
				result.Goal = &domain.GoalTurnResult{Status: goal.Status, Objective: goal.Objective, Note: goal.Note}
			}
		}
	}()
	if settled {
		return domain.TurnResult{Text: goalReply}
	}
	if err := r.persist(); err != nil {
		return nativeFailure(err)
	}
	if options.reviewResult != nil && !options.autoReview {
		return r.reviewHandoff(ctx, turn)
	}
	if text == "/compact" {
		reply := "Context compacted."
		if err := r.compact(ctx, manualCut(r.cfg.Conversation.Messages)); errors.Is(err, errNothingToCompact) {
			reply = "Nothing to compact yet."
		} else if err != nil {
			return nativeFailure(err)
		}
		r.notice(turn, reply)
		return domain.TurnResult{Text: reply}
	}
	stepLimit := nativeDefaultTurnStepLimit
	if r.cfg.LoadTurnStepLimit != nil {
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
		message, usage, err := r.infer(ctx, turn, false)
		budgetReached := pursuing && r.stopAtGoalBudget(turn, goal)
		r.measure(usage, len(r.cfg.Conversation.Messages))
		result.InputTokens += usage.Input
		result.OutputTokens += usage.Output
		if usage.CostUSD != nil {
			result.CostUSD += *usage.CostUSD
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
		start := len(r.cfg.Conversation.Messages)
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
			if r.drainOrFinishSteering(turn) {
				continue
			}
			return result
		}
		r.reportContext(ctx)
		for i, call := range message.ToolCalls {
			if err = ctx.Err(); err != nil {
				return nativeFailure(err)
			}
			output, toolErr := r.executeTurnTool(ctx, turn, call, options)
			if toolErr != nil {
				failure := "Tool error: " + toolErr.Error()
				if output != "" {
					failure += "\n" + output
				}
				output = failure
			}
			r.cfg.Conversation.Messages[start+i].Text = output
			if err = r.persist(); err != nil {
				return nativeFailure(err)
			}
		}
	}
	return nativeFailure(fmt.Errorf("native turn reached the %d-step limit; send a message to continue", stepLimit))
}

func (r *NativeRuntime) executeTurnTool(ctx context.Context, turn domain.TurnID, call domain.ModelToolCall, options nativeTurnOptions) (string, error) {
	if options.autoReview {
		switch call.Name {
		case "spawn_agent", "wait_agent", "send_agent", "stop_agent":
			return "", errors.New("complete the auto-review turn in the current session")
		}
		if options.reviewReadOnly && call.Name != "bash" && r.cfg.Tools.NeedsApproval(call) {
			return "", errors.New("tool blocked in read-only review")
		}
	}
	return r.execute(ctx, turn, call, options.reviewReadOnly)
}
func nativeFailure(err error) domain.TurnResult {
	return domain.TurnResult{IsError: true, Error: err.Error()}
}
func (r *NativeRuntime) drainSteering(turn domain.TurnID) bool {
	r.mu.Lock()
	texts := r.steering
	r.steering = nil
	r.mu.Unlock()
	r.absorb(turn, texts)
	return len(texts) > 0
}
func (r *NativeRuntime) finishSteering(turn domain.TurnID) {
	r.mu.Lock()
	r.acceptingSteer = false
	texts := r.steering
	r.steering = nil
	r.mu.Unlock()
	r.absorb(turn, texts)
}
func (r *NativeRuntime) drainOrFinishSteering(turn domain.TurnID) bool {
	r.mu.Lock()
	texts := r.steering
	r.steering = nil
	if len(texts) == 0 {
		r.acceptingSteer = false
	}
	r.mu.Unlock()
	r.absorb(turn, texts)
	return len(texts) > 0
}
func (r *NativeRuntime) infer(ctx context.Context, turn domain.TurnID, handoff bool) (domain.ModelMessage, domain.ModelUsage, error) {
	instructions := r.cfg.Instructions
	name := ""
	var tools []domain.ModelTool
	if handoff {
		instructions, name = reviewHandoffInstructions, "review_handoff"
	} else {
		tools = r.definitions()
	}
	id := domain.ItemID(rand.Text())
	reasoningID := domain.ItemID(rand.Text())
	r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: id, SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming, Name: name}})
	reasoningStarted := false
	profile := r.modelFor(ctx)
	res, err := r.stream(ctx, domain.ModelRequest{Model: profile.model, Effort: profile.effort, SessionID: r.cfg.SessionID, Instructions: instructions, Messages: r.messagesWithProjectReferences(), Tools: tools}, func(delta domain.ModelDelta) error {
		if err := ctx.Err(); err != nil {
			return err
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
	if call.Name == planTool.Name {
		return r.updatePlan(turn, call)
	}
	item := domain.Item{ID: domain.ItemID(rand.Text()), SessionID: r.cfg.SessionID, TurnID: turn, Kind: domain.ItemToolCall, Status: domain.ItemStreaming, Name: call.Name, Input: call.Arguments}
	if call.Name == "bash" {
		item.Kind = domain.ItemCommand
	}
	r.Emit(domain.Event{Type: domain.EventItemUpdated, Item: &item})
	defer func() {
		done := item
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
	}()
	known := false
	for _, tool := range r.definitions() {
		if tool.Name == call.Name {
			known = true
			break
		}
	}
	if !known {
		return "", fmt.Errorf("unknown tool %q", call.Name)
	}
	if call.Name == "ask_user" {
		return r.question(ctx, turn, item.ID, call)
	}
	effect, err := r.checkPermissionRule(ctx, call)
	if err != nil {
		return "", err
	}
	needsApproval := r.cfg.Tools.NeedsApproval(call)
	execute := r.cfg.Tools.Execute
	if reviewReadOnly || r.cfg.PermissionMode == "read-only" {
		switch {
		case call.Name == "bash" && r.cfg.ReadOnlyShell != nil:
			execute = r.cfg.ReadOnlyShell
			needsApproval = false
		case (call.Name == "bash" || needsApproval) && reviewReadOnly:
			return "", errors.New("tool blocked in read-only review")
		case call.Name == "bash" || needsApproval:
			return "", errors.New("tool blocked in read-only mode")
		}
	}
	if (needsApproval && effect != domain.NativePermissionAllow || effect == domain.NativePermissionAsk) && r.cfg.PermissionMode != "full-access" {
		grant, valid := permissionGrant(call)
		if valid && r.grants[grant] {
			return execute(ctx, call)
		}
		answer, askErr := r.ask(ctx, turn, item.ID, call)
		if askErr != nil {
			return "", askErr
		}
		if !answer.Allow {
			return "", fmt.Errorf("permission denied: %s", answer.Message)
		}
		if _, err := r.checkPermissionRule(ctx, call); err != nil {
			return "", err
		}
		if answer.AllowForSession && valid {
			r.grants[grant] = true
		}
	}
	return execute(ctx, call)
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

func (r *NativeRuntime) ask(ctx context.Context, turn domain.TurnID, item domain.ItemID, call domain.ModelToolCall) (RequestAnswer, error) {
	id := domain.RequestID(rand.Text())
	payload, _ := json.Marshal(map[string]any{"toolName": call.Name, "input": call.Arguments})
	req := domain.Request{ID: id, SessionID: r.cfg.SessionID, TurnID: turn, ItemID: item, Kind: domain.RequestPermission, Title: "Allow " + call.Name, Prompt: "Session approval applies only to this tool with the same arguments.", Payload: payload, State: domain.RequestPending}
	return r.waitRequest(ctx, req)
}
func (r *NativeRuntime) waitRequest(ctx context.Context, req domain.Request) (RequestAnswer, error) {
	id := req.ID
	ch := make(chan RequestAnswer, 1)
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
		return RequestAnswer{}, ctx.Err()
	case answer := <-ch:
		resolved := req
		resolved.State = domain.RequestResolved
		resolved.Answer, _ = json.Marshal(answer)
		r.Emit(domain.Event{Type: domain.EventRequestResolved, Request: &resolved})
		return answer, nil
	}
}

var _ AgentRuntime = (*NativeRuntime)(nil)

func (r *NativeRuntime) definitions() []domain.ModelTool {
	return append(r.cfg.Tools.Definitions(), planTool, domain.ModelTool{Name: "ask_user", Description: "Ask the user a question and wait for their answer.", Parameters: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string"},"options":{"type":"array","items":{"type":"string"}}},"required":["question"],"additionalProperties":false}`)})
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
