// Command fakeagy implements the stock Antigravity CLI (`agy 1.6.1`) contracts
// (`agy acp`, `agy models`, `agy usage --json`, `agy --version`) deterministically
// without network calls or subscription spend, for unit and Playwright E2E suites.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type storedTurn struct {
	User      string `json:"user"`
	Assistant string `json:"assistant"`
}

type storedSession struct {
	ID     string       `json:"id"`
	Cwd    string       `json:"cwd"`
	Model  string       `json:"model"`
	Effort string       `json:"effort"`
	Mode   string       `json:"mode"`
	Title  string       `json:"title"`
	Turns  []storedTurn `json:"turns"`
}

type stateStore struct {
	mu       sync.Mutex
	dir      string
	Next     int                       `json:"next"`
	Sessions map[string]*storedSession `json:"sessions"`
}

func openStore(dir string) *stateStore {
	s := &stateStore{dir: dir, Sessions: map[string]*storedSession{}}
	if dir != "" {
		if raw, err := os.ReadFile(filepath.Join(dir, "sessions.json")); err == nil {
			_ = json.Unmarshal(raw, s)
			if s.Sessions == nil {
				s.Sessions = map[string]*storedSession{}
			}
		}
	}
	return s
}

func (s *stateStore) saveLocked() {
	if s.dir == "" {
		return
	}
	_ = os.MkdirAll(s.dir, 0o700)
	if raw, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(filepath.Join(s.dir, "sessions.json"), raw, 0o600)
	}
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-v":
			fmt.Println("1.6.1")
			return
		case "models":
			printModels()
			return
		case "usage":
			printUsage()
			return
		case "acp":
			runACP(openStore(os.Getenv("FAKEAGY_DATA")))
			return
		}
	}
	fmt.Fprintln(os.Stderr, "fakeagy: expected subcommand acp, models, usage, or --version")
	os.Exit(2)
}

func printModels() {
	fmt.Print("\r⠋ Fetching available models...\r" +
		"gemini-4-neon-high            Gemini Neon (High)\n" +
		"gemini-4-neon-xhigh           Gemini Neon (XHigh)\n" +
		"gemini-4-neon-medium          Gemini Neon (Medium)\n" +
		"gemini-4-neon-low             Gemini Neon (Low)\n" +
		"gemini-4-carbon-medium        Gemini Carbon (Medium)\n" +
		"gemini-4-carbon-high          Gemini Carbon (High)\n" +
		"gemini-4-carbon-low           Gemini Carbon (Low)\n" +
		"gemini-4-hydrogen-high        Gemini Hydrogen (High)\n" +
		"gemini-4-hydrogen-medium      Gemini Hydrogen (Medium)\n" +
		"gemini-4-hydrogen-low         Gemini Hydrogen (Low)\n" +
		"gemini-pro-orchestrator-neon  Orchestrator (Neon)\n")
}

func printUsage() {
	if os.Getenv("FAKEAGY_LOGGED_OUT") == "1" {
		fmt.Fprintln(os.Stderr, "Authentication required: run `agy login` first.")
		os.Exit(1)
	}
	now := time.Now().UTC()
	reset5h := now.Add(4 * time.Hour).Format(time.RFC3339)
	resetWeek := now.Add(72 * time.Hour).Format(time.RFC3339)
	out := map[string]any{
		"conversation_id": "",
		"status":          "SUCCESS",
		"command": map[string]any{
			"name": "usage",
			"data": map[string]any{
				"description": "Subscription quota summary.",
				"groups": []map[string]any{
					{
						"name": "Gemini Models",
						"buckets": []map[string]any{
							{"id": "gemini-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.64, "reset_time": resetWeek},
							{"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0.80, "reset_time": reset5h},
						},
					},
					{
						"name": "Claude and GPT models",
						"buckets": []map[string]any{
							{"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 1.0},
							{"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 1.0},
						},
					},
				},
			},
		},
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}

func runACP(store *stateStore) {
	var writeMu sync.Mutex
	write := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = os.Stdout.Write(append(b, '\n'))
		writeMu.Unlock()
	}

	availableModels := []map[string]any{
		{"modelId": "gemini-4-neon-high", "name": "Gemini Neon (High)"},
		{"modelId": "gemini-4-neon-xhigh", "name": "Gemini Neon (XHigh)"},
		{"modelId": "gemini-4-neon-medium", "name": "Gemini Neon (Medium)"},
		{"modelId": "gemini-4-neon-low", "name": "Gemini Neon (Low)"},
		{"modelId": "gemini-4-carbon-medium", "name": "Gemini Carbon (Medium)"},
		{"modelId": "gemini-4-carbon-high", "name": "Gemini Carbon (High)"},
		{"modelId": "gemini-4-carbon-low", "name": "Gemini Carbon (Low)"},
		{"modelId": "gemini-4-hydrogen-high", "name": "Gemini Hydrogen (High)"},
		{"modelId": "gemini-4-hydrogen-medium", "name": "Gemini Hydrogen (Medium)"},
		{"modelId": "gemini-4-hydrogen-low", "name": "Gemini Hydrogen (Low)"},
		{"modelId": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
	}

	configOptions := func(sess *storedSession) []map[string]any {
		return []map[string]any{
			{
				"id": "model", "name": "Model", "category": "model", "type": "select",
				"currentValue": sess.Model,
				"options": []map[string]any{
					{"value": "gemini-4-neon", "name": "Gemini Neon"},
					{"value": "gemini-4-carbon", "name": "Gemini Carbon"},
					{"value": "gemini-4-hydrogen", "name": "Gemini Hydrogen"},
					{"value": "gemini-pro-orchestrator-neon", "name": "Orchestrator (Neon)"},
				},
			},
			{
				"id": "thought_level", "name": "Thinking Level", "category": "thought_level", "type": "select",
				"currentValue": sess.Effort,
				"options": []map[string]any{
					{"value": "low", "name": "Low"},
					{"value": "medium", "name": "Medium"},
					{"value": "high", "name": "High"},
					{"value": "xhigh", "name": "Extra"},
				},
			},
			{
				"id": "mode", "name": "Mode", "category": "mode", "type": "select",
				"currentValue": sess.Mode,
				"options": []map[string]any{
					{"value": "default", "name": "Default", "description": "Ask before edits and commands."},
					{"value": "accept-edits", "name": "Accept edits", "description": "Approve file edits in the workspace without asking."},
					{"value": "auto", "name": "Auto", "description": "Approve edits and safe commands."},
					{"value": "plan", "name": "Plan", "description": "Plan carefully before executing a task."},
				},
			},
		}
	}

	sessionPayload := func(sess *storedSession) map[string]any {
		curVariant := sess.Model
		if sess.Effort != "" && !strings.HasPrefix(sess.Model, "gemini-pro-orchestrator") {
			curVariant = sess.Model + "-" + sess.Effort
		}
		return map[string]any{
			"sessionId": sess.ID,
			"models": map[string]any{
				"availableModels": availableModels,
				"currentModelId":  curVariant,
			},
			"modes": map[string]any{
				"currentModeId": sess.Mode,
				"availableModes": []map[string]any{
					{"id": "default", "name": "Default"},
					{"id": "accept-edits", "name": "Accept edits"},
					{"id": "auto", "name": "Auto"},
					{"id": "plan", "name": "Plan"},
				},
			},
			"configOptions": configOptions(sess),
			"_meta": map[string]any{
				"antigravity": map[string]any{
					"tier": map[string]any{"name": "Google AI Ultra", "id": "g1-ultra-tier"},
				},
			},
		}
	}

	sendUpdate := func(sid string, update map[string]any) {
		write(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params":  map[string]any{"sessionId": sid, "update": update},
		})
	}

	cancelled := make(chan struct{}, 1)
	permReplies := make(chan string, 4)
	requests := make(chan rpcEnvelope, 32)

	go func() {
		reader := bufio.NewReaderSize(os.Stdin, 64<<10)
		for {
			var line []byte
			var err error
			for {
				frag, rErr := reader.ReadSlice('\n')
				line = append(line, frag...)
				if rErr != bufio.ErrBufferFull {
					err = rErr
					break
				}
			}
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				var env rpcEnvelope
				if json.Unmarshal(trimmed, &env) == nil {
					switch {
					case env.Method == "session/cancel":
						select {
						case cancelled <- struct{}{}:
						default:
						}
					case env.Method == "" && len(env.Result) > 0:
						var pr struct {
							Outcome struct {
								OptionID string `json:"optionId"`
							} `json:"outcome"`
						}
						_ = json.Unmarshal(env.Result, &pr)
						permReplies <- pr.Outcome.OptionID
					case env.Method != "":
						requests <- env
					}
				}
			}
			if err != nil {
				close(requests)
				return
			}
		}
	}()

	permSeq := 0
	for req := range requests {
		switch req.Method {
		case "initialize":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "Antigravity ACP Server", "version": "1.6.2"},
					"agentCapabilities": map[string]any{
						"loadSession":         true,
						"promptCapabilities":  map[string]any{"image": true},
						"sessionCapabilities": map[string]any{"fork": map[string]any{}, "load": map[string]any{}},
					},
				},
			})

		case "session/new":
			var p struct {
				Cwd string `json:"cwd"`
			}
			_ = json.Unmarshal(req.Params, &p)
			store.mu.Lock()
			store.Next++
			sid := fmt.Sprintf("agy_%d", store.Next)
			sess := &storedSession{
				ID:     sid,
				Cwd:    p.Cwd,
				Model:  "gemini-4-neon",
				Effort: "high",
				Mode:   "default",
			}
			store.Sessions[sid] = sess
			store.saveLocked()
			payload := sessionPayload(sess)
			store.mu.Unlock()

			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": payload})
			sendUpdate(sid, map[string]any{
				"sessionUpdate": "available_commands_update",
				"availableCommands": []map[string]any{
					{"name": "goal", "description": "Run until the goal is complete."},
					{"name": "compact", "description": "Compact conversation context."},
					{"name": "plan", "description": "Plan before executing."},
					{"name": "usage", "description": "Show quota usage."},
				},
			})

		case "session/load":
			var p struct {
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
			}
			_ = json.Unmarshal(req.Params, &p)
			store.mu.Lock()
			sess, ok := store.Sessions[p.SessionID]
			if !ok {
				sess = &storedSession{ID: p.SessionID, Cwd: p.Cwd, Model: "gemini-4-neon", Effort: "high", Mode: "default"}
				store.Sessions[p.SessionID] = sess
				store.saveLocked()
			}
			turns := append([]storedTurn(nil), sess.Turns...)
			payload := sessionPayload(sess)
			store.mu.Unlock()

			for i, tr := range turns {
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "user_message_chunk",
					"content":       map[string]any{"type": "text", "text": tr.User},
				})
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": tr.Assistant},
					"messageId":     fmt.Sprintf("replay-%d", i+1),
				})
			}
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": payload})

		case "session/fork":
			var p struct {
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
			}
			_ = json.Unmarshal(req.Params, &p)
			store.mu.Lock()
			store.Next++
			sid := fmt.Sprintf("agy_fork_%d", store.Next)
			src := store.Sessions[p.SessionID]
			forked := &storedSession{
				ID:     sid,
				Cwd:    p.Cwd,
				Model:  "gemini-4-neon",
				Effort: "high",
				Mode:   "default",
			}
			if src != nil {
				forked.Model = src.Model
				forked.Effort = src.Effort
				forked.Mode = src.Mode
				forked.Turns = append([]storedTurn(nil), src.Turns...)
			}
			store.Sessions[sid] = forked
			store.saveLocked()
			payload := sessionPayload(forked)
			store.mu.Unlock()
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": payload})

		case "session/set_config_option":
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.ConfigID == "mode" && p.Value != "default" && p.Value != "plan" && p.Value != "accept-edits" && p.Value != "auto" {
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32602, "message": "unsupported mode"}})
				continue
			}
			store.mu.Lock()
			sess, ok := store.Sessions[p.SessionID]
			if !ok {
				sess = &storedSession{ID: p.SessionID, Model: "gemini-4-neon", Effort: "high", Mode: "default"}
				store.Sessions[p.SessionID] = sess
			}
			switch p.ConfigID {
			case "model":
				sess.Model = p.Value
			case "thought_level":
				sess.Effort = p.Value
			case "mode":
				sess.Mode = p.Value
			}
			store.saveLocked()
			opts := configOptions(sess)
			store.mu.Unlock()
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"configOptions": opts}})

		case "session/prompt":
			// Drain stale cancel signals before starting a new turn.
			select {
			case <-cancelled:
			default:
			}
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(req.Params, &p)
			var textParts []string
			images := 0
			for _, b := range p.Prompt {
				if b.Type == "image" {
					images++
				} else if b.Text != "" {
					textParts = append(textParts, b.Text)
				}
			}
			promptText := strings.TrimSpace(strings.Join(textParts, "\n"))

			if promptText == "slow" || promptText == "child" {
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "agent_thought_chunk",
					"content":       map[string]any{"type": "text", "text": "Working on long task…"},
					"messageId":     "slow-thought",
				})
				<-cancelled
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"stopReason": "cancelled"},
				})
				continue
			}

			reply := "echo: " + promptText
			if images > 0 {
				reply = fmt.Sprintf("%s [images=%d]", reply, images)
			}
			if key, ok := strings.CutPrefix(promptText, "env:"); ok {
				reply = fmt.Sprintf("env:%s=%s", key, os.Getenv(strings.TrimSpace(key)))
			}
			if promptText == "permission flag?" {
				fullAccess := false
				for _, arg := range os.Args[2:] {
					if arg == "--dangerously-skip-permissions" {
						fullAccess = true
					}
				}
				reply = fmt.Sprintf("permission flag: %t", fullAccess)
			}

			switch promptText {
			case "tools":
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "agent_thought_chunk",
					"content":       map[string]any{"type": "text", "text": "Inspecting workspace before writing probe.txt."},
					"messageId":     "t-tools",
				})
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "call_write_1",
					"name":          "write_file",
					"kind":          "edit",
					"status":        "completed",
					"rawInput":      map[string]any{"Path": "/tmp/probe.txt", "Content": "hello"},
					"content": []map[string]any{
						{"type": "diff", "path": "/tmp/probe.txt", "newText": "hello"},
					},
				})

			case "permission":
				permSeq++
				tcID := fmt.Sprintf("call_perm_%d", permSeq)
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    tcID,
					"name":          "run_command",
					"kind":          "execute",
					"status":        "pending",
					"title":         "uname -s",
					"rawInput":      map[string]any{"CommandLine": "uname -s", "toolSummary": "Check OS kernel"},
				})
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      fmt.Sprintf("perm_%d", permSeq),
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"toolCall": map[string]any{
							"toolCallId": tcID,
							"name":       "run_command",
							"kind":       "execute",
							"status":     "pending",
							"title":      "uname -s",
							"rawInput":   map[string]any{"CommandLine": "uname -s", "toolSummary": "Check OS kernel"},
						},
						"options": []map[string]any{
							{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
							{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
						},
					},
				})
				choice := <-permReplies
				if choice == "allow" {
					sendUpdate(p.SessionID, map[string]any{
						"sessionUpdate": "tool_call_update",
						"toolCallId":    tcID,
						"name":          "run_command",
						"kind":          "execute",
						"status":        "completed",
						"rawOutput":     "Darwin",
					})
					reply = "approved"
				} else {
					sendUpdate(p.SessionID, map[string]any{
						"sessionUpdate": "tool_call_update",
						"toolCallId":    tcID,
						"name":          "run_command",
						"kind":          "execute",
						"status":        "failed",
						"rawOutput":     "user denied permission",
					})
					reply = "denied"
				}
			}

			store.mu.Lock()
			sess, ok := store.Sessions[p.SessionID]
			firstTurn := false
			if ok {
				firstTurn = len(sess.Turns) == 0 && sess.Title == ""
				if firstTurn && promptText != "" {
					sess.Title = promptText
				}
				sess.Turns = append(sess.Turns, storedTurn{User: promptText, Assistant: reply})
				store.saveLocked()
			}
			store.mu.Unlock()

			if firstTurn && promptText != "" {
				sendUpdate(p.SessionID, map[string]any{
					"sessionUpdate": "session_info_update",
					"title":         promptText,
				})
			}

			sendUpdate(p.SessionID, map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": reply},
				"messageId":     fmt.Sprintf("msg-%d", time.Now().UnixNano()),
			})
			sendUpdate(p.SessionID, map[string]any{
				"sessionUpdate": "usage_update",
				"used":          1200,
				"size":          1048576,
				"_meta": map[string]any{
					"antigravity": map[string]any{
						"turnUsage": map[string]any{"inputTokens": 1000, "outputTokens": 200, "totalTokens": 1200},
					},
				},
			})
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"stopReason": "end_turn",
					"usage":      map[string]any{"inputTokens": 1000, "outputTokens": 200, "totalTokens": 1200},
				},
			})
		}
	}
}
