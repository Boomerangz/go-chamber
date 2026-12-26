package nativecore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/dsx/internal/domain"
)

const (
	workflowMaxArgBytes     = 256 << 10
	workflowMaxArgsObjBytes = 16 << 10
	workflowMaxSteps        = 32
	workflowMaxForeach      = 64
	workflowMaxPromptBytes  = 128 << 10
	workflowMaxOutputBytes  = 64 << 10
	workflowMaxConcurrency  = 4
	workflowDefaultConcurr  = 2
	workflowDefaultTimeout  = 600
	workflowMaxTimeout      = 3600
	workflowDefaultMaxAgent = 8
	workflowMaxAgentsCap    = 16
)

var (
	ErrSubagentSlotBusy = errors.New("subagent tree active slot limit reached")

	workflowNameRe   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	workflowStepIDRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	workflowVarRe    = regexp.MustCompile(`\$\{([^{}]+)\}`)

	workflowDisallowedTools = map[string]bool{
		"workflow":         true,
		"spawn_agent":      true,
		"wait_agent":       true,
		"send_agent":       true,
		"stop_agent":       true,
		"list_agents":      true,
		"list_models":      true,
		"ask_user":         true,
		"update_plan":      true,
		"todo_write":       true,
		"context_status":   true,
		"context_compact":  true,
		"team_task_create": true,
		"team_task_list":   true,
		"team_task_get":    true,
		"team_task_update": true,
		"get_goal":         true,
		"create_goal":      true,
		"update_goal":      true,
		"schedule_list":    true,
		"schedule_view":    true,
		"schedule_create":  true,
		"schedule_edit":    true,
	}
)

type WorkflowAgentSpec struct {
	Prompt         string
	Title          string
	Model          string
	PermissionMode string
}

type WorkflowOutcome struct {
	SessionID domain.SessionID `json:"sessionId"`
	Status    string           `json:"status"` // completed | failed | interrupted | cancelled
	Result    string           `json:"result,omitempty"`
	Error     string           `json:"error,omitempty"`
}

type WorkflowAgents interface {
	StartWorkflowChild(ctx context.Context, spec WorkflowAgentSpec) (domain.SessionID, error)
	WaitWorkflowChild(ctx context.Context, id domain.SessionID, limit time.Duration) (WorkflowOutcome, error)
	InterruptWorkflowChild(ctx context.Context, id domain.SessionID) error
}

type workflowSpec struct {
	Name           string          `json:"name"`
	Description    string          `json:"description,omitempty"`
	Args           map[string]any  `json:"args,omitempty"`
	Steps          []workflowStep  `json:"steps"`
	TimeoutSeconds int             `json:"timeoutSeconds,omitempty"`
	MaxAgents      int             `json:"maxAgents,omitempty"`
	rawArgs        json.RawMessage `json:"-"`
}

type workflowStep struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"` // agent | tool
	Prompt         string         `json:"prompt,omitempty"`
	Foreach        string         `json:"foreach,omitempty"`
	Concurrency    int            `json:"concurrency,omitempty"`
	Title          string         `json:"title,omitempty"`
	Model          string         `json:"model,omitempty"`
	PermissionMode string         `json:"permission_mode,omitempty"`
	Tool           string         `json:"tool,omitempty"`
	Arguments      map[string]any `json:"arguments,omitempty"`
}

var workflowTool = domain.ModelTool{
	Name:        "workflow",
	Description: "Execute a declarative multi-step JSON workflow with sequential/fan-out Native subagent steps and ordinary tool steps. Use for structured fan-out or multi-step pipelines; use spawn_agent for 1-2 simple delegations.",
	Parameters: json.RawMessage(`{
		"type":"object",
		"properties":{
			"name":{"type":"string","description":"kebab-case workflow name (<=64 chars)"},
			"description":{"type":"string","description":"short summary (<=500 chars)"},
			"args":{"type":"object","description":"plain JSON input parameters (<=16 KiB)"},
			"steps":{"type":"array","minItems":1,"maxItems":32,"items":{
				"type":"object",
				"properties":{
					"id":{"type":"string"},
					"kind":{"type":"string","enum":["agent","tool"]},
					"prompt":{"type":"string"},
					"foreach":{"type":"string"},
					"concurrency":{"type":"integer","minimum":1,"maximum":4},
					"title":{"type":"string"},
					"model":{"type":"string"},
					"permission_mode":{"type":"string","enum":["read-only","safety-net","full-access"]},
					"tool":{"type":"string"},
					"arguments":{"type":"object"}
				},
				"required":["id","kind"],
				"additionalProperties":false
			}},
			"timeoutSeconds":{"type":"integer","minimum":1,"maximum":3600},
			"maxAgents":{"type":"integer","minimum":1,"maximum":16}
		},
		"required":["name","steps"],
		"additionalProperties":false
	}`),
}

func parseWorkflowSpec(raw json.RawMessage, availableTools map[string]bool) (workflowSpec, error) {
	if len(raw) == 0 || len(raw) > workflowMaxArgBytes {
		return workflowSpec{}, fmt.Errorf("workflow arguments must be 1..%d bytes", workflowMaxArgBytes)
	}
	var spec workflowSpec
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return workflowSpec{}, fmt.Errorf("invalid workflow JSON: %w", err)
	}
	if dec.More() {
		return workflowSpec{}, errors.New("unexpected trailing data in workflow arguments")
	}
	if !workflowNameRe.MatchString(spec.Name) || len(spec.Name) > 64 {
		return workflowSpec{}, fmt.Errorf("workflow name %q must be kebab-case <= 64 chars", spec.Name)
	}
	if len(spec.Description) > 500 {
		return workflowSpec{}, errors.New("workflow description exceeds 500 bytes")
	}
	if spec.Args != nil {
		b, err := json.Marshal(spec.Args)
		if err != nil || len(b) > workflowMaxArgsObjBytes {
			return workflowSpec{}, fmt.Errorf("workflow args exceed %d bytes", workflowMaxArgsObjBytes)
		}
		spec.rawArgs = b
	}
	if len(spec.Steps) == 0 || len(spec.Steps) > workflowMaxSteps {
		return workflowSpec{}, fmt.Errorf("workflow must have 1..%d steps", workflowMaxSteps)
	}
	if spec.TimeoutSeconds == 0 {
		spec.TimeoutSeconds = workflowDefaultTimeout
	}
	if spec.TimeoutSeconds < 1 || spec.TimeoutSeconds > workflowMaxTimeout {
		return workflowSpec{}, fmt.Errorf("timeoutSeconds must be 1..%d", workflowMaxTimeout)
	}
	if spec.MaxAgents == 0 {
		spec.MaxAgents = workflowDefaultMaxAgent
	}
	if spec.MaxAgents < 1 || spec.MaxAgents > workflowMaxAgentsCap {
		return workflowSpec{}, fmt.Errorf("maxAgents must be 1..%d", workflowMaxAgentsCap)
	}
	seenIDs := make(map[string]bool, len(spec.Steps))
	for i := range spec.Steps {
		st := &spec.Steps[i]
		if !workflowStepIDRe.MatchString(st.ID) {
			return workflowSpec{}, fmt.Errorf("invalid step id %q", st.ID)
		}
		if seenIDs[st.ID] {
			return workflowSpec{}, fmt.Errorf("duplicate step id %q", st.ID)
		}
		seenIDs[st.ID] = true
		switch st.Kind {
		case "agent":
			if st.PermissionMode == "auto" {
				return workflowSpec{}, fmt.Errorf("agent step %q: auto is unavailable; omit permission_mode or use read-only", st.ID)
			}
			if strings.TrimSpace(st.Prompt) == "" {
				return workflowSpec{}, fmt.Errorf("agent step %q requires non-empty prompt", st.ID)
			}
			if st.Tool != "" || len(st.Arguments) > 0 {
				return workflowSpec{}, fmt.Errorf("agent step %q cannot set tool or arguments", st.ID)
			}
			if st.Concurrency == 0 {
				st.Concurrency = workflowDefaultConcurr
			}
			if st.Concurrency < 1 || st.Concurrency > workflowMaxConcurrency {
				return workflowSpec{}, fmt.Errorf("step %q concurrency must be 1..%d", st.ID, workflowMaxConcurrency)
			}
		case "tool":
			if st.Tool == "" {
				return workflowSpec{}, fmt.Errorf("tool step %q requires tool name", st.ID)
			}
			if st.Prompt != "" || st.Foreach != "" || st.Model != "" || st.PermissionMode != "" || st.Concurrency != 0 {
				return workflowSpec{}, fmt.Errorf("tool step %q cannot set agent-only fields", st.ID)
			}
			if workflowDisallowedTools[st.Tool] {
				return workflowSpec{}, fmt.Errorf("tool %q is not allowed inside workflow steps", st.Tool)
			}
			if availableTools != nil && !availableTools[st.Tool] {
				return workflowSpec{}, fmt.Errorf("unknown or unavailable tool %q in step %q", st.Tool, st.ID)
			}
		default:
			return workflowSpec{}, fmt.Errorf("step %q has invalid kind %q", st.ID, st.Kind)
		}
	}
	return spec, nil
}

func resolveWorkflowPath(path string, scope map[string]any) (any, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("empty template placeholder")
	}
	var cur any = scope
	i := 0
	for i < len(path) {
		switch path[i] {
		case '.':
			i++
			continue
		case '[':
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed index in %q", path)
			}
			idxStr := path[i+1 : i+end]
			idx, err := strconv.Atoi(idxStr)
			if err != nil || idx < 0 {
				return nil, fmt.Errorf("invalid array index %q in %q", idxStr, path)
			}
			arr, ok := cur.([]any)
			if !ok || idx >= len(arr) {
				return nil, fmt.Errorf("index [%d] out of range in %q", idx, path)
			}
			cur = arr[idx]
			i += end + 1
		default:
			start := i
			for i < len(path) && path[i] != '.' && path[i] != '[' {
				i++
			}
			key := path[start:i]
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("cannot access %q in %q", key, path)
			}
			val, exists := m[key]
			if !exists {
				return nil, fmt.Errorf("missing template path %q", path)
			}
			cur = val
		}
	}
	return cur, nil
}

func formatWorkflowScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

func resolveWorkflowString(tmpl string, scope map[string]any) (string, error) {
	var firstErr error
	out := workflowVarRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		if firstErr != nil {
			return match
		}
		key := match[2 : len(match)-1]
		val, err := resolveWorkflowPath(key, scope)
		if err != nil {
			firstErr = err
			return match
		}
		return formatWorkflowScalar(val)
	})
	if firstErr != nil {
		return "", firstErr
	}
	return out, nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func resolveWorkflowValue(v any, scope map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}") &&
			strings.Count(trimmed, "${") == 1 && strings.IndexByte(trimmed, '}') == len(trimmed)-1 && trimmed == x {
			return resolveWorkflowPath(trimmed[2:len(trimmed)-1], scope)
		}
		return resolveWorkflowString(x, scope)
	case map[string]any:
		res := make(map[string]any, len(x))
		for k, val := range x {
			r, err := resolveWorkflowValue(val, scope)
			if err != nil {
				return nil, err
			}
			res[k] = r
		}
		return res, nil
	case []any:
		res := make([]any, len(x))
		for i, val := range x {
			r, err := resolveWorkflowValue(val, scope)
			if err != nil {
				return nil, err
			}
			res[i] = r
		}
		return res, nil
	default:
		return v, nil
	}
}

func (r *NativeRuntime) executeWorkflowTool(ctx context.Context, turn domain.TurnID, step int, call domain.ModelToolCall, reviewReadOnly bool) (string, error) {
	if !r.isRootAgent() {
		return "", errors.New("workflow is only available to the root Native session")
	}
	if r.cfg.WorkflowAgents == nil {
		return "", errors.New("workflow orchestration is not configured")
	}
	avail := make(map[string]bool)
	for _, d := range r.definitions() {
		avail[d.Name] = true
	}
	spec, err := parseWorkflowSpec(call.Arguments, avail)
	if err != nil {
		return "", err
	}
	runID := "wf-" + rand.Text()
	wfCtx, cancel := context.WithTimeout(ctx, time.Duration(spec.TimeoutSeconds)*time.Second)
	defer cancel()

	var agentsStarted atomic.Int32
	var activeMu sync.Mutex
	activeChildren := make(map[domain.SessionID]bool)
	interruptAll := func() {
		activeMu.Lock()
		ids := make([]domain.SessionID, 0, len(activeChildren))
		for id := range activeChildren {
			ids = append(ids, id)
		}
		activeMu.Unlock()
		for _, id := range ids {
			_ = r.cfg.WorkflowAgents.InterruptWorkflowChild(context.Background(), id)
		}
	}

	stepResults := make(map[string]any, len(spec.Steps))
	baseScope := func() map[string]any {
		args := spec.Args
		if args == nil {
			args = map[string]any{}
		}
		return map[string]any{
			"args":  args,
			"steps": stepResults,
		}
	}

	runAgentOnce := func(runCtx context.Context, st workflowStep, scope map[string]any) (WorkflowOutcome, error) {
		prompt, err := resolveWorkflowString(st.Prompt, scope)
		if err != nil {
			return WorkflowOutcome{}, err
		}
		if len(prompt) > workflowMaxPromptBytes {
			return WorkflowOutcome{}, fmt.Errorf("step %q prompt exceeds %d bytes", st.ID, workflowMaxPromptBytes)
		}
		if int(agentsStarted.Add(1)) > spec.MaxAgents {
			agentsStarted.Add(-1)
			return WorkflowOutcome{}, fmt.Errorf("AGENT_CAP: workflow exceeded maxAgents=%d", spec.MaxAgents)
		}
		title := fmt.Sprintf("workflow %s: %s", spec.Name, st.ID)
		if st.Title != "" {
			if resolved, err := resolveWorkflowString(st.Title, scope); err == nil && strings.TrimSpace(resolved) != "" {
				title = fmt.Sprintf("workflow %s: %s", spec.Name, strings.TrimSpace(resolved))
			}
		}
		if len(title) > 120 {
			title = truncateUTF8(title, 120)
		}
		var childID domain.SessionID
		for {
			if err := runCtx.Err(); err != nil {
				agentsStarted.Add(-1)
				return WorkflowOutcome{}, err
			}
			var startErr error
			childID, startErr = r.cfg.WorkflowAgents.StartWorkflowChild(runCtx, WorkflowAgentSpec{
				Prompt:         prompt,
				Title:          title,
				Model:          st.Model,
				PermissionMode: st.PermissionMode,
			})
			if errors.Is(startErr, ErrSubagentSlotBusy) {
				select {
				case <-runCtx.Done():
					agentsStarted.Add(-1)
					return WorkflowOutcome{}, runCtx.Err()
				case <-time.After(25 * time.Millisecond):
					continue
				}
			}
			if startErr != nil {
				return WorkflowOutcome{Status: "failed", Error: startErr.Error()}, nil
			}
			break
		}
		activeMu.Lock()
		activeChildren[childID] = true
		activeMu.Unlock()
		defer func() {
			activeMu.Lock()
			delete(activeChildren, childID)
			activeMu.Unlock()
		}()
		outcome, waitErr := r.cfg.WorkflowAgents.WaitWorkflowChild(runCtx, childID, 0)
		if waitErr != nil {
			if runCtx.Err() != nil {
				_ = r.cfg.WorkflowAgents.InterruptWorkflowChild(context.Background(), childID)
				return WorkflowOutcome{SessionID: childID, Status: "cancelled", Error: waitErr.Error()}, runCtx.Err()
			}
			return WorkflowOutcome{SessionID: childID, Status: "failed", Error: waitErr.Error()}, nil
		}
		return outcome, nil
	}

	failWorkflow := func(reason error) (string, error) {
		cancel()
		interruptAll()
		return "", fmt.Errorf("workflow %q failed (agentsStarted=%d): %w", spec.Name, agentsStarted.Load(), reason)
	}

	for _, st := range spec.Steps {
		if err := wfCtx.Err(); err != nil {
			return failWorkflow(err)
		}
		switch st.Kind {
		case "tool":
			resolvedArgs := map[string]any{}
			if st.Arguments != nil {
				val, err := resolveWorkflowValue(st.Arguments, baseScope())
				if err != nil {
					return failWorkflow(fmt.Errorf("step %q arguments: %w", st.ID, err))
				}
				m, ok := val.(map[string]any)
				if !ok {
					return failWorkflow(fmt.Errorf("step %q arguments must resolve to an object", st.ID))
				}
				resolvedArgs = m
			}
			argBytes, err := json.Marshal(resolvedArgs)
			if err != nil {
				return failWorkflow(err)
			}
			subCall := domain.ModelToolCall{
				ID:        "wf-" + st.ID + "-" + rand.Text(),
				Name:      st.Tool,
				Arguments: argBytes,
			}
			out, _, toolErr := r.executeToolWithImage(wfCtx, turn, step, subCall, toolExecOptions{reviewReadOnly: reviewReadOnly})
			if toolErr != nil {
				return failWorkflow(fmt.Errorf("tool step %q (%s): %w", st.ID, st.Tool, toolErr))
			}
			stepResults[st.ID] = map[string]any{
				"status": "completed",
				"result": out,
			}
		case "agent":
			if st.Foreach == "" {
				outcome, fatalErr := runAgentOnce(wfCtx, st, baseScope())
				if fatalErr != nil {
					return failWorkflow(fatalErr)
				}
				stepResults[st.ID] = map[string]any{
					"sessionId": string(outcome.SessionID),
					"status":    outcome.Status,
					"result":    outcome.Result,
					"error":     outcome.Error,
				}
				continue
			}
			rawList, err := resolveWorkflowValue(st.Foreach, baseScope())
			if err != nil {
				return failWorkflow(fmt.Errorf("step %q foreach: %w", st.ID, err))
			}
			items, ok := rawList.([]any)
			if !ok {
				return failWorkflow(fmt.Errorf("step %q foreach must resolve to an array", st.ID))
			}
			if len(items) > workflowMaxForeach {
				return failWorkflow(fmt.Errorf("step %q foreach has %d items, max is %d", st.ID, len(items), workflowMaxForeach))
			}
			outcomes := make([]any, len(items))
			sem := make(chan struct{}, st.Concurrency)
			var wg sync.WaitGroup
			var fatalMu sync.Mutex
			var fatalErr error
			stepCtx, stepCancel := context.WithCancel(wfCtx)
		foreachLoop:
			for idx, item := range items {
				select {
				case <-stepCtx.Done():
					break foreachLoop
				case sem <- struct{}{}:
				}
				if stepCtx.Err() != nil {
					<-sem
					break foreachLoop
				}
				wg.Add(1)
				go func(i int, it any) {
					defer wg.Done()
					defer func() { <-sem }()
					scope := baseScope()
					scope["item"] = it
					scope["index"] = i
					out, fErr := runAgentOnce(stepCtx, st, scope)
					if fErr != nil {
						fatalMu.Lock()
						if fatalErr == nil {
							fatalErr = fErr
						}
						fatalMu.Unlock()
						stepCancel()
						return
					}
					outcomes[i] = map[string]any{
						"sessionId": string(out.SessionID),
						"status":    out.Status,
						"result":    out.Result,
						"error":     out.Error,
					}
				}(idx, item)
			}
			wg.Wait()
			stepCancel()
			if fatalErr != nil {
				return failWorkflow(fatalErr)
			}
			if err := wfCtx.Err(); err != nil {
				return failWorkflow(err)
			}
			stepResults[st.ID] = map[string]any{"items": outcomes}
		}
	}

	payload, err := json.Marshal(map[string]any{
		"runId":         runID,
		"name":          spec.Name,
		"agentsStarted": int(agentsStarted.Load()),
		"result":        map[string]any{"steps": stepResults},
	})
	if err != nil {
		return "", err
	}
	res := string(payload)
	if len(res) > workflowMaxOutputBytes {
		cut := truncateUTF8(res, workflowMaxOutputBytes)
		extra := utf8.RuneCountInString(res[len(cut):])
		res = cut + fmt.Sprintf("… [truncated: %d more chars]", extra)
	}
	return res, nil
}
