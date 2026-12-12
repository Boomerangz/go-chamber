// Command fakecodex emulates `codex app-server` (JSON-RPC 2.0 over stdio) for
// tests and e2e runs, so scenarios are deterministic and never spend
// subscription quota. It is installed as a binary named `codex` on PATH.
//
// Modes (FAKECODEX_MODE):
//
//	auto       (default) echo the prompt, or prompt for approval / ask a
//	           question when the prompt mentions "permission" / "ask"
//	echo       always stream "echo: <prompt>"
//	permission always request command approval, then continue
//	question   always ask one requestUserInput question, then continue
//	exit-after-turn  echo the prompt, then exit right after turn/completed
//
// Like the real server, approvalsReviewer (thread/start, thread/resume,
// turn/start; it sticks to the thread) set to "auto_review" settles approval
// requests without asking the client.
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type msg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
}

var seq int

// reviewers holds the approval reviewer per thread.
var reviewers = map[string]string{}

// policies holds the approval policy and sandbox type per thread; like the
// real server, turn/start overrides stick to the thread. Policy "never"
// runs commands without asking.
var policies = map[string][2]string{}
var failedHandoffs = map[string]bool{}

var histories = map[string][]map[string]any{}

func setPolicy(threadID string, params json.RawMessage) {
	var p struct {
		ApprovalPolicy *string `json:"approvalPolicy"`
		SandboxPolicy  *struct {
			Type string `json:"type"`
		} `json:"sandboxPolicy"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	cur := policies[threadID]
	if p.ApprovalPolicy != nil {
		cur[0] = *p.ApprovalPolicy
	}
	if p.SandboxPolicy != nil {
		cur[1] = p.SandboxPolicy.Type
	}
	policies[threadID] = cur
}

// models holds the model and effort per thread; like the real server,
// turn/start overrides apply to that turn and the following ones.
var models = map[string][2]string{}

func setModel(threadID string, params json.RawMessage) {
	var p struct {
		Model  *string `json:"model"`
		Effort *string `json:"effort"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	cur := models[threadID]
	if p.Model != nil {
		cur[0] = *p.Model
	}
	if p.Effort != nil {
		cur[1] = *p.Effort
	}
	models[threadID] = cur
}

func effort(name string, efforts ...string) map[string]any {
	opts := []map[string]any{}
	for _, e := range efforts {
		opts = append(opts, map[string]any{"reasoningEffort": e, "description": e + " effort"})
	}
	return map[string]any{
		"id": name, "model": name, "displayName": strings.ToUpper(name[:1]) + name[1:],
		"description": "fake model " + name, "hidden": false, "isDefault": name == "fake-large",
		"defaultReasoningEffort": "medium", "supportedReasoningEfforts": opts,
	}
}

func setReviewer(threadID string, params json.RawMessage) {
	var p struct {
		ApprovalsReviewer *string `json:"approvalsReviewer"`
	}
	if json.Unmarshal(params, &p) == nil && p.ApprovalsReviewer != nil {
		reviewers[threadID] = *p.ApprovalsReviewer
	}
}

var out *bufio.Writer
var enc *json.Encoder

func main() {
	out = bufio.NewWriter(os.Stdout)
	defer func() { _ = out.Flush() }()
	enc = json.NewEncoder(out)

	mode := envOr("FAKECODEX_MODE", "auto")
	var extraModel string
	if file := os.Getenv("FAKECODEX_MODEL_FILE"); file != "" {
		data, _ := os.ReadFile(file)
		extraModel = strings.TrimSpace(string(data))
	}
	if pidfile := os.Getenv("FAKECODEX_CHILD_PIDFILE"); pidfile != "" {
		// A shell command the server started.
		child := exec.Command("sleep", "20")
		if child.Start() == nil {
			_ = os.WriteFile(pidfile, []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		}
	}
	pending := map[string]func(result json.RawMessage){}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		var m msg
		if err := json.Unmarshal(scanner.Bytes(), &m); err != nil {
			continue
		}
		if m.Method == "" {
			if fn := pending[idKey(m.ID)]; fn != nil {
				delete(pending, idKey(m.ID))
				fn(m.Result)
			}
			continue
		}
		switch m.Method {
		case "initialize":
			respond(m.ID, map[string]any{"userAgent": "fakecodex", "codexHome": "/tmp", "platformFamily": "unix"})
		case "initialized":
			// notification, no reply
		case "thread/start":
			var p struct {
				Cwd   string `json:"cwd"`
				Model string `json:"model"`
			}
			_ = json.Unmarshal(m.Params, &p)
			threadID := nextID("thread")
			setReviewer(threadID, m.Params)
			setModel(threadID, m.Params)
			respond(m.ID, map[string]any{"approvalPolicy": "on-request", "sandbox": map[string]any{"type": "workspaceWrite"}, "thread": map[string]any{
				"id": threadID, "cwd": p.Cwd, "model": p.Model, "turns": []any{},
			}})
		case "thread/unsubscribe":
			// Unloading preserves persisted history and settings for resume.
			respond(m.ID, map[string]any{"status": "unsubscribed"})
		case "thread/resume":
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			setReviewer(p.ThreadID, m.Params)
			setModel(p.ThreadID, m.Params)
			respond(m.ID, map[string]any{"thread": map[string]any{
				"id": p.ThreadID, "turns": histories[p.ThreadID],
			}})
		case "thread/fork":
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			threadID := nextID("thread")
			histories[threadID] = append([]map[string]any(nil), histories[p.ThreadID]...)
			setReviewer(threadID, m.Params)
			setModel(threadID, m.Params)
			respond(m.ID, map[string]any{"thread": map[string]any{
				"id": threadID, "turns": histories[threadID],
			}})
		case "turn/start":
			var p struct {
				ThreadID string `json:"threadId"`
				Input    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					Path string `json:"path"`
				} `json:"input"`
			}
			_ = json.Unmarshal(m.Params, &p)
			setReviewer(p.ThreadID, m.Params)
			setModel(p.ThreadID, m.Params)
			setPolicy(p.ThreadID, m.Params)
			text := ""
			for _, in := range p.Input {
				switch in.Type {
				case "text":
					text += in.Text
				case "localImage":
					// Echo what arrived so tests can check the path.
					if st, err := os.Stat(in.Path); err == nil {
						text += "[image " + strconv.FormatInt(st.Size(), 10) + " bytes] "
					}
				}
			}
			if strings.HasPrefix(text, "Continue the work from session ") && strings.Contains(text, "gc-fork-send-error-") && !failedHandoffs[p.ThreadID] {
				failedHandoffs[p.ThreadID] = true
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": "injected bootstrap delivery failure"}})
				_ = out.Flush()
				continue
			}
			turnID := nextID("turn")
			histories[p.ThreadID] = append(histories[p.ThreadID], map[string]any{"id": turnID, "items": []any{map[string]any{"id": nextID("user"), "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}}})
			respond(m.ID, map[string]any{"turn": map[string]any{"id": turnID, "status": "inProgress", "items": []any{}}})
			startTurn(mode, p.ThreadID, turnID, text, pending)
		case "thread/list":
			// Two pages: the second holds an untitled thread and a subagent's.
			var p struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.Cursor == "" {
				respond(m.ID, map[string]any{"nextCursor": "page-2", "data": []any{historyThread()}})
			} else {
				respond(m.ID, map[string]any{"data": []any{
					map[string]any{"id": "thread-untitled", "cwd": "/work", "preview": "second page preview", "updatedAt": 1789000000},
					map[string]any{"id": "thread-child", "cwd": "/work", "preview": "sub", "parentThreadId": "thread-history", "updatedAt": 1789000001},
				}})
			}
		case "thread/turns/list":
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ThreadID != "thread-history" {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32600, "message": "thread not found"}})
				_ = out.Flush()
				continue
			}
			// Newest first, like the real server.
			respond(m.ID, map[string]any{"data": []any{
				map[string]any{"id": "turn-h2", "status": "completed", "items": []any{
					map[string]any{"type": "agentMessage", "id": "item-h4", "text": "Pushed."},
				}},
				map[string]any{"id": "turn-h1", "status": "completed", "items": []any{
					map[string]any{"type": "userMessage", "id": "item-h1", "content": []any{map[string]any{"type": "text", "text": "tidy the readme"}}},
					map[string]any{"type": "reasoning", "id": "item-h2", "summary": []any{"Look at the headings."}, "content": []any{}},
					map[string]any{"type": "agentMessage", "id": "item-h3", "text": "Done."},
				}},
			}})
		case "skills/list":
			var p struct {
				Cwds []string `json:"cwds"`
			}
			_ = json.Unmarshal(m.Params, &p)
			cwd := ""
			if len(p.Cwds) > 0 {
				cwd = p.Cwds[0]
			}
			respond(m.ID, map[string]any{"data": []any{map[string]any{"cwd": cwd, "errors": []any{}, "skills": []any{
				map[string]any{"name": "pdf", "description": "Long PDF description", "shortDescription": "Read and write PDFs",
					"enabled": true, "path": "/skills/pdf/SKILL.md", "scope": "user"},
				map[string]any{"name": "off", "description": "Disabled", "enabled": false, "path": "/skills/off/SKILL.md", "scope": "user"},
				map[string]any{"name": "review", "description": "Review the working tree", "enabled": true,
					"path": cwd + "/.codex/skills/review/SKILL.md", "scope": "repo"},
			}}}})
		case "model/list":
			catalog := []any{
				effort("fake-large", "low", "medium", "high"),
				effort("fake-small", "low", "medium"),
			}
			if extraModel != "" {
				catalog = append(catalog, effort(extraModel, "low", "medium", "high"))
			}
			respond(m.ID, map[string]any{"data": catalog, "nextCursor": nil})
		case "account/rateLimits/read":
			respond(m.ID, map[string]any{"rateLimits": map[string]any{
				"primary":   map[string]any{"usedPercent": 25, "resetsAt": time.Now().Add(5 * time.Hour).Unix(), "windowDurationMins": 300},
				"secondary": map[string]any{"usedPercent": 5, "windowDurationMins": 10080},
				"planType":  "plus",
			}})
		case "account/read":
			if envOr("FAKECODEX_LOGGED_IN", "") != "" {
				respond(m.ID, map[string]any{"account": map[string]any{"type": "chatgpt", "email": "dev@example.com", "planType": "plus"}})
			} else {
				respond(m.ID, map[string]any{"account": nil, "requiresOpenaiAuth": true})
			}
		case "account/login/start":
			respond(m.ID, map[string]any{"type": "chatgptDeviceCode", "loginId": "login-1", "userCode": "ABCD-EFGH", "verificationUrl": "https://example.com/device"})
		case "thread/goal/set":
			// Like the real server (0.160.1): an active goal starts turns on
			// its own until the agent marks it complete.
			var p struct {
				ThreadID    string  `json:"threadId"`
				Objective   *string `json:"objective"`
				Status      *string `json:"status"`
				TokenBudget *int64  `json:"tokenBudget"`
			}
			_ = json.Unmarshal(m.Params, &p)
			goal := goals[p.ThreadID]
			if goal == nil {
				if p.Objective == nil {
					respondError(m.ID, "thread has no goal")
					continue
				}
				goal = map[string]any{"threadId": p.ThreadID, "tokenBudget": nil, "tokensUsed": 0, "timeUsedSeconds": 0, "createdAt": 1, "updatedAt": 1}
				goals[p.ThreadID] = goal
			}
			if p.Objective != nil {
				goal["objective"] = *p.Objective
			}
			if p.Status != nil {
				goal["status"] = *p.Status
			}
			if p.TokenBudget != nil {
				goal["tokenBudget"] = *p.TokenBudget
			}
			respond(m.ID, map[string]any{"goal": goal})
			notify("thread/goal/updated", map[string]any{"threadId": p.ThreadID, "turnId": nil, "goal": goal})
			if goal["status"] == "active" {
				objective, _ := goal["objective"].(string)
				replyTurn(p.ThreadID, nextID("turn"), objective, "goal: working on "+objective)
				final := nextID("turn")
				goal["status"], goal["tokensUsed"] = "complete", 42
				notify("thread/goal/updated", map[string]any{"threadId": p.ThreadID, "turnId": final, "goal": goal})
				replyTurn(p.ThreadID, final, objective, "goal: done")
			}
		case "thread/goal/get":
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			respond(m.ID, map[string]any{"goal": goals[p.ThreadID]})
		case "thread/goal/clear":
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			_, had := goals[p.ThreadID]
			delete(goals, p.ThreadID)
			respond(m.ID, map[string]any{"cleared": had})
			notify("thread/goal/cleared", map[string]any{"threadId": p.ThreadID})
		case "turn/steer":
			respond(m.ID, map[string]any{})
		case "turn/interrupt":
			// Like the real server: the turn ends as interrupted and the
			// requests it waited on are withdrawn.
			var p struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			respond(m.ID, map[string]any{})
			if reqs, open := openTurns[p.TurnID]; open {
				for _, req := range reqs {
					delete(pending, req)
					notify("serverRequest/resolved", map[string]any{"threadId": p.ThreadID, "requestId": req})
				}
				turnCompleted(p.ThreadID, p.TurnID, "interrupted", "", "")
			}
		default:
			respond(m.ID, map[string]any{})
		}
	}
	_ = out.Flush()
}

func startTurn(mode, threadID, turnID, text string, pending map[string]func(json.RawMessage)) {
	low := strings.ToLower(text)
	switch mode {
	case "permission":
		permissionTurn(threadID, turnID, text, pending)
	case "question":
		questionTurn(threadID, turnID, pending)
	case "collab":
		collabTurn(threadID, turnID, text)
	case "exit-after-turn":
		echoTurn(threadID, turnID, text)
		_ = out.Flush()
		os.Exit(0)
	default: // auto
		switch {
		case strings.Contains(low, "permission"):
			permissionTurn(threadID, turnID, text, pending)
		case strings.Contains(low, "ask"):
			questionTurn(threadID, turnID, pending)
		case strings.Contains(low, "busy child"):
			busyChildTurn(threadID, turnID)
		case strings.Contains(low, "collab"):
			collabTurn(threadID, turnID, text)
		case strings.Contains(low, "hook"):
			hookTurn(threadID, turnID)
		case strings.Contains(low, "current mode"):
			pol := policies[threadID]
			replyTurn(threadID, turnID, text, "mode: "+pol[0]+" "+pol[1])
		case strings.Contains(low, "which model"):
			m := models[threadID]
			replyTurn(threadID, turnID, text, "model: "+m[0]+" effort: "+m[1])
		default:
			echoTurn(threadID, turnID, text)
		}
	}
}

// hookTurn runs a silent userPromptSubmit hook and answers, then a user Stop
// hook blocks with feedback (as with a real ~/.codex/hooks.json) and the
// agent answers again.
func hookTurn(threadID, turnID string) {
	turnStarted(threadID, turnID)
	notify("hook/completed", map[string]any{"threadId": threadID, "turnId": turnID, "run": map[string]any{
		"id": "userPromptSubmit:0:/fake/hooks.json", "eventName": "userPromptSubmit", "handlerType": "command", "executionMode": "sync",
		"scope": "turn", "sourcePath": "/fake/hooks.json", "source": "user", "displayOrder": 0,
		"status": "completed", "startedAt": 1, "entries": []any{},
	}})
	message := func(text string) string {
		id := nextID("msg")
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "agentMessage", "id": id, "text": text}})
		return id
	}
	message("first answer")
	run := func(status string, entries []any) map[string]any {
		return map[string]any{"threadId": threadID, "turnId": turnID, "run": map[string]any{
			"id": "stop:0:/fake/hooks.json", "eventName": "stop", "handlerType": "command", "executionMode": "sync",
			"scope": "turn", "sourcePath": "/fake/hooks.json", "source": "user", "displayOrder": 0,
			"status": status, "statusMessage": "Fake Reflection", "startedAt": 1, "entries": entries,
		}}
	}
	notify("hook/started", run("running", []any{}))
	notify("hook/completed", run("blocked", []any{map[string]any{"kind": "feedback", "text": "Check your work first."}}))
	notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID, "item": map[string]any{
		"type": "hookPrompt", "id": nextID("msg"), "fragments": []any{map[string]any{"text": "Check your work first.", "hookRunId": "stop:0"}}}})
	last := message("checked after hook")
	turnCompleted(threadID, turnID, "completed", last, "checked after hook")
}

func echoTurn(threadID, turnID, text string) {
	replyTurn(threadID, turnID, text, "echo: "+text)
}

func replyTurn(threadID, turnID, text, answer string) {
	turnStarted(threadID, turnID)
	itemID := nextID("msg")
	notify("item/started", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "agentMessage", "id": itemID, "text": ""}})
	for _, chunk := range chunks(answer, 3) {
		notify("item/agentMessage/delta", map[string]any{"threadId": threadID, "turnId": turnID, "itemId": itemID, "delta": chunk})
	}
	notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "agentMessage", "id": itemID, "text": answer}})
	notify("thread/tokenUsage/updated", map[string]any{"threadId": threadID, "turnId": turnID,
		"tokenUsage": map[string]any{"total": map[string]any{"inputTokens": len(text), "outputTokens": len(answer), "totalTokens": len(text) + len(answer)}}})
	turnCompleted(threadID, turnID, "completed", itemID, answer)
}

func permissionTurn(threadID, turnID, text string, pending map[string]func(json.RawMessage)) {
	turnStarted(threadID, turnID)
	itemID := nextID("cmd")
	notify("item/started", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "commandExecution", "id": itemID, "command": text, "status": "inProgress"}})
	reqID := nextID("appr")
	openTurns[turnID] = append(openTurns[turnID], reqID)
	pending[reqID] = func(result json.RawMessage) {
		var r struct {
			Decision string `json:"decision"`
		}
		_ = json.Unmarshal(result, &r)
		allowed := r.Decision == "accept" || r.Decision == "acceptForSession"
		status, exit, answer := "failed", 1, "denied"
		if allowed {
			status, exit, answer = "completed", 0, "approved: "+text
		}
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "commandExecution", "id": itemID, "command": text,
				"aggregatedOutput": answer, "exitCode": exit, "status": status}})
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "agentMessage", "id": "agent-final-" + turnID, "text": answer}})
		turnCompleted(threadID, turnID, "completed", "agent-final-"+turnID, answer)
	}
	if reviewers[threadID] == "auto_review" || policies[threadID][0] == "never" {
		delete(pending, reqID)
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "commandExecution", "id": itemID, "command": text,
				"aggregatedOutput": "auto-approved: " + text, "exitCode": 0, "status": "completed"}})
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "agentMessage", "id": "agent-final-" + turnID, "text": "auto-approved: " + text}})
		turnCompleted(threadID, turnID, "completed", "agent-final-"+turnID, "auto-approved: "+text)
		return
	}
	serverRequest(reqID, "item/commandExecution/requestApproval", map[string]any{
		"threadId": threadID, "turnId": turnID, "itemId": itemID, "command": text, "reason": "destructive",
	})
}

func questionTurn(threadID, turnID string, pending map[string]func(json.RawMessage)) {
	turnStarted(threadID, turnID)
	reqID := nextID("ask")
	openTurns[turnID] = append(openTurns[turnID], reqID)
	pending[reqID] = func(result json.RawMessage) {
		var r struct {
			Answers map[string]struct {
				Answers []string `json:"answers"`
			} `json:"answers"`
		}
		_ = json.Unmarshal(result, &r)
		answer := "answered"
		for id, a := range r.Answers {
			answer = "answered " + id + ": " + strings.Join(a.Answers, ",")
		}
		notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"type": "agentMessage", "id": "agent-final-" + turnID, "text": answer}})
		turnCompleted(threadID, turnID, "completed", "agent-final-"+turnID, answer)
	}
	serverRequest(reqID, "item/tool/requestUserInput", map[string]any{
		"threadId": threadID, "turnId": turnID, "itemId": nextID("q"), "isBlocking": true,
		"questions": []any{map[string]any{
			"id": "q1", "header": "Choice", "question": "Which option should we use?",
			"options": []any{
				map[string]any{"label": "Alpha", "description": "first"},
				map[string]any{"label": "Beta", "description": "second"},
			},
		}},
	})
}

// collabTurn spawns a child thread (collab agent) and streams its activity.
func collabTurn(threadID, turnID, text string) {
	turnStarted(threadID, turnID)
	itemID := nextID("collab")
	childThread := "child-" + itemID
	childTurn := nextID("turn")
	notify("item/started", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "collabAgentToolCall", "id": itemID, "prompt": "child task",
			"receiverThreadIds": []string{childThread}, "senderThreadId": threadID, "status": "inProgress"}})
	notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "collabAgentToolCall", "id": itemID, "prompt": "child task",
			"receiverThreadIds": []string{childThread}, "senderThreadId": threadID, "status": "completed"}})
	notify("item/started", map[string]any{"threadId": childThread, "turnId": childTurn,
		"item": map[string]any{"type": "agentMessage", "id": "child-msg", "text": ""}})
	notify("item/agentMessage/delta", map[string]any{"threadId": childThread, "turnId": childTurn,
		"itemId": "child-msg", "delta": "child working"})
	notify("item/completed", map[string]any{"threadId": childThread, "turnId": childTurn,
		"item": map[string]any{"type": "agentMessage", "id": "child-msg", "text": "child working"}})
	turnCompleted(threadID, turnID, "completed", nextID("final"), "collab started")
}

// busyChildTurn spawns a child thread whose turn keeps running, and keeps
// the parent's turn running too, so either can be interrupted on its own.
func busyChildTurn(threadID, turnID string) {
	turnStarted(threadID, turnID)
	itemID := nextID("collab")
	childThread := "child-" + itemID
	notify("item/started", map[string]any{"threadId": threadID, "turnId": turnID,
		"item": map[string]any{"type": "collabAgentToolCall", "id": itemID, "prompt": "child task",
			"receiverThreadIds": []string{childThread}, "senderThreadId": threadID, "status": "inProgress"}})
	turnStarted(childThread, nextID("turn"))
}

// openTurns holds each running turn's server requests.
var openTurns = map[string][]string{}

// goals holds each thread's goal as the wire object.
var goals = map[string]map[string]any{}

func turnStarted(threadID, turnID string) {
	openTurns[turnID] = nil
	notify("turn/started", map[string]any{"threadId": threadID,
		"turn": map[string]any{"id": turnID, "status": "inProgress", "items": []any{}}})
}

func turnCompleted(threadID, turnID, status, itemID, text string) {
	delete(openTurns, turnID)
	items := []any{}
	if itemID != "" {
		items = append(items, map[string]any{"type": "agentMessage", "id": itemID, "text": text})
	}
	for _, turn := range histories[threadID] {
		if turn["id"] == turnID {
			turn["status"] = status
			turn["items"] = append(turn["items"].([]any), items...)
		}
	}

	notify("turn/completed", map[string]any{"threadId": threadID,
		"turn": map[string]any{"id": turnID, "status": status, "items": items}})
}

func notify(method string, params any) {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	_ = out.Flush()
}

func serverRequest(id string, method string, params any) {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	_ = out.Flush()
}

func respondError(id json.RawMessage, message string) {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32600, "message": message}})
	_ = out.Flush()
}

func respond(id json.RawMessage, result any) {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	_ = out.Flush()
}

// historyThread is the recorded thread thread/list and thread/read describe.
func historyThread() map[string]any {
	return map[string]any{"id": "thread-history", "cwd": "/work", "name": "Tidy the README", "preview": "tidy the readme", "updatedAt": 1790000000}
}

func nextID(prefix string) string {
	for {
		seq++
		id := prefix + "-" + strconv.Itoa(seq)
		if prefix == "thread" {
			if _, exists := models[id]; exists {
				continue
			}
		}
		return id
	}
}

func idKey(id json.RawMessage) string {
	var s string
	if json.Unmarshal(id, &s) == nil {
		return s
	}
	return string(id)
}

func chunks(s string, n int) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	return append(out, s)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
