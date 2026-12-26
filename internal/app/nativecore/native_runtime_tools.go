package nativecore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/extensions"
	"github.com/igorzygin/dsx/internal/domain"
)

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

type toolExecOptions struct {
	reviewReadOnly bool
	autoReview     bool
}

func (r *NativeRuntime) executeTool(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, reviewReadOnly, autoReview bool) (string, error) {
	output, _, err := r.executeToolWithImage(ctx, turn, step, call, toolExecOptions{reviewReadOnly: reviewReadOnly, autoReview: autoReview})
	return output, err
}

func (r *NativeRuntime) executeToolWithImage(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, opts toolExecOptions) (output string, image domain.ModelImage, err error) {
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
	if opts.autoReview {
		switch call.Name {
		case "spawn_agent", "wait_agent", "send_agent", "stop_agent", "list_agents", "session_send_message",
			workflowTool.Name, "team_task_create", "team_task_list", "team_task_get", "team_task_update":
			return "", domain.ModelImage{}, errors.New("complete the auto-review turn in the current session")
		}
		if opts.reviewReadOnly && call.Name != "bash" {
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
			out, execErr = r.executeWorkflowTool(execCtx, turn, step, c, opts.reviewReadOnly)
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
	if opts.reviewReadOnly || r.cfg.PermissionMode == "read-only" {
		switch {
		case call.Name == "bash" && r.cfg.ReadOnlyShell != nil:
			execute = func(ctx context.Context, c domain.ModelToolCall) (string, domain.ModelImage, error) {
				out, execErr := r.cfg.ReadOnlyShell(ctx, c)
				return out, domain.ModelImage{}, execErr
			}
			needsApproval = false
		case (call.Name == "bash" || needsApproval) && opts.reviewReadOnly:
			err = errors.New("tool blocked in read-only review")
			return "", domain.ModelImage{}, err
		case call.Name == "bash" || needsApproval:
			err = errors.New("tool blocked in read-only mode")
			return "", domain.ModelImage{}, err
		}
	}
	var safetyReason string
	var safetyHost string
	if !opts.reviewReadOnly && r.cfg.PermissionMode == "safety-net" {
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
