package antigravity

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type mapper struct {
	mu          sync.Mutex
	session     domain.SessionID
	prefix      string
	turn        domain.TurnID
	seq         int
	items       map[string]*domain.Item
	order       []string
	activeBlock map[domain.ItemKind]string
	requests    map[domain.RequestID]*domain.Request
	cmds        []app.Command
	lastUsage   turnUsage
	priorInput  int64
	priorOutput int64
	denials     int
}

func newMapper(session domain.SessionID) *mapper {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return &mapper{
		session:     session,
		prefix:      hex.EncodeToString(b[:]),
		items:       map[string]*domain.Item{},
		activeBlock: map[domain.ItemKind]string{},
		requests:    map[domain.RequestID]*domain.Request{},
	}
}

func (m *mapper) beginTurn(turn domain.TurnID) []domain.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turn = turn
	m.items = map[string]*domain.Item{}
	m.order = nil
	m.activeBlock = map[domain.ItemKind]string{}
	m.lastUsage = turnUsage{}
	m.denials = 0
	return []domain.Event{{SessionID: m.session, Type: domain.EventTurnStarted}}
}

func (m *mapper) commands() []app.Command {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]app.Command(nil), m.cmds...)
}

func (m *mapper) handleUpdate(u sessionUpdate, loading bool) []domain.Event {
	return m.handleUpdateWithState(u, loading, true)
}

func (m *mapper) handleUpdateWithState(u sessionUpdate, loading, turnActive bool) []domain.Event {
	m.mu.Lock()
	defer m.mu.Unlock()

	if u.SessionUpdate == "available_commands_update" && len(u.AvailableCommands) > 0 {
		cmds := make([]app.Command, 0, len(u.AvailableCommands))
		for _, c := range u.AvailableCommands {
			name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
			if name == "" {
				continue
			}
			cmds = append(cmds, app.Command{
				Name:        name,
				Description: strings.TrimSpace(c.Description),
				Insert:      "/" + name,
			})
		}
		m.cmds = cmds
		return nil
	}

	if loading {
		return nil
	}

	if u.SessionUpdate == "session_info_update" {
		if title := strings.TrimSpace(u.Title); title != "" {
			return []domain.Event{{SessionID: m.session, Type: domain.EventTitle, Title: title}}
		}
		return nil
	}

	if !turnActive || m.turn == "" {
		return nil
	}

	switch u.SessionUpdate {
	case "usage_update":
		if tu := u.Meta.Antigravity.TurnUsage; tu != nil {
			m.lastUsage = *tu
			if tu.TotalTokens > 0 || tu.InputTokens > 0 || tu.OutputTokens > 0 {
				inTok := m.priorInput + tu.InputTokens
				outTok := m.priorOutput + tu.OutputTokens
				total := inTok + outTok
				if tu.TotalTokens > tu.InputTokens+tu.OutputTokens {
					total = m.priorInput + m.priorOutput + tu.TotalTokens
				}
				return []domain.Event{{
					SessionID: m.session,
					Type:      domain.EventUsage,
					Usage: &domain.Usage{
						InputTokens:  inTok,
						OutputTokens: outTok,
						TotalTokens:  total,
					},
				}}
			}
		}
		return nil

	case "agent_thought_chunk":
		block, ok := u.Content.singleBlock()
		if !ok || block.Text == "" {
			return nil
		}
		return m.appendStreamChunk(domain.ItemReasoning, u.MessageID, block.Text)

	case "agent_message_chunk":
		block, ok := u.Content.singleBlock()
		if !ok || block.Text == "" {
			return nil
		}
		var out []domain.Event
		out = append(out, m.closeBlock(domain.ItemReasoning)...)
		out = append(out, m.appendStreamChunk(domain.ItemAssistantMessage, u.MessageID, block.Text)...)
		return domain.DetachItems(out)

	case "plan":
		if len(u.Entries) == 0 {
			return nil
		}
		var lines []string
		for _, e := range u.Entries {
			text := strings.TrimSpace(e.Content)
			if text == "" {
				continue
			}
			mark := "- [ ] "
			if e.Status == "completed" || e.Status == "done" {
				mark = "- [x] "
			}
			lines = append(lines, mark+text)
		}
		if len(lines) == 0 {
			return nil
		}
		it, out := m.ensureItem("plan", domain.ItemPlan)
		it.Text = strings.Join(lines, "\n")
		out = append(out, m.itemEvent(it))
		return domain.DetachItems(out)

	case "tool_call", "tool_call_update":
		if u.ToolCallID == "" {
			return nil
		}
		var out []domain.Event
		out = append(out, m.closeBlock(domain.ItemReasoning)...)
		out = append(out, m.closeBlock(domain.ItemAssistantMessage)...)
		out = append(out, m.applyToolUpdate(u)...)
		return domain.DetachItems(out)
	}

	return nil
}

func (m *mapper) appendStreamChunk(kind domain.ItemKind, messageID, chunk string) []domain.Event {
	key := m.activeBlock[kind]
	if messageID != "" {
		candidate := string(kind) + ":" + messageID
		if existing, ok := m.items[candidate]; !ok || !existing.Status.Terminal() {
			key = candidate
		}
	}
	if key == "" {
		m.seq++
		key = fmt.Sprintf("%s:%d", kind, m.seq)
	}
	m.activeBlock[kind] = key

	it, out := m.ensureItem(key, kind)
	it.AppendText(chunk)
	out = append(out, domain.Event{
		SessionID: m.session,
		Type:      domain.EventTextDelta,
		Delta:     &domain.Delta{ItemID: it.ID, Text: chunk},
	})
	return domain.DetachItems(out)
}

func (m *mapper) closeBlock(kind domain.ItemKind) []domain.Event {
	key := m.activeBlock[kind]
	if key == "" {
		return nil
	}
	delete(m.activeBlock, kind)
	it := m.items[key]
	if it == nil || it.Status.Terminal() {
		return nil
	}
	_ = it.SetStatus(domain.ItemCompleted)
	return domain.DetachItems([]domain.Event{m.itemEvent(it)})
}

func (m *mapper) ensureItem(key string, kind domain.ItemKind) (*domain.Item, []domain.Event) {
	if it, ok := m.items[key]; ok {
		return it, nil
	}
	id := domain.ItemID(fmt.Sprintf("agy-%s-%s", m.prefix, sanitizeID(key)))
	it, _ := domain.NewItem(id, m.session, m.turn, "", kind)
	_ = it.SetStatus(domain.ItemStreaming)
	m.items[key] = it
	m.order = append(m.order, key)
	return it, []domain.Event{m.itemEvent(it)}
}

func (m *mapper) applyToolUpdate(u sessionUpdate) []domain.Event {
	key := "tool:" + u.ToolCallID
	kind := classifyToolKind(u.Kind, u.Name)
	it, out := m.ensureItem(key, kind)
	before := *it

	if kind != domain.ItemToolCall || it.Kind == domain.ItemToolCall {
		it.Kind = kind
	}
	if u.Name != "" {
		it.Name = u.Name
	} else if it.Name == "" && u.Title != "" {
		it.Name = u.Title
	}

	rawIn := u.RawInput
	if len(rawIn) == 0 {
		rawIn = u.Args
	}
	if len(rawIn) > 0 {
		normIn, path := normalizeToolInput(rawIn)
		it.Input = normIn
		if path != "" && it.Path == "" {
			it.Path = path
		}
	}
	if it.Path == "" && len(u.Locations) > 0 && u.Locations[0].Path != "" {
		it.Path = u.Locations[0].Path
	}

	var contentTexts []string
	for _, tc := range u.Content.toolContents() {
		switch tc.Type {
		case "diff":
			if tc.Path != "" && it.Path == "" {
				it.Path = tc.Path
			}
			it.Kind = domain.ItemFileChange
			it.Diff = buildUnifiedDiff(tc.OldText, tc.NewText)
		case "content":
			if tc.Content.Text != "" {
				contentTexts = append(contentTexts, tc.Content.Text)
			}
		}
	}
	if len(contentTexts) > 0 {
		it.Text = strings.Join(contentTexts, "\n")
	}
	if it.Text == "" && len(u.RawOutput) > 0 {
		var s string
		if json.Unmarshal(u.RawOutput, &s) == nil && s != "" {
			it.Text = s
		}
	}

	switch u.Status {
	case "completed":
		if !it.Status.Terminal() {
			_ = it.SetStatus(domain.ItemCompleted)
		}
	case "failed":
		if !it.Status.Terminal() {
			_ = it.SetStatus(domain.ItemFailed)
		}
	}

	if !reflect.DeepEqual(before, *it) {
		out = append(out, m.itemEvent(it))
	}
	return out
}

func (m *mapper) openPermission(rpcID string, p permRequestParams) []domain.Event {
	m.mu.Lock()
	defer m.mu.Unlock()

	toolName := p.ToolCall.Name
	if toolName == "" {
		toolName = p.ToolCall.Title
	}
	if toolName == "" {
		toolName = "tool"
	}
	rawIn := p.ToolCall.RawInput
	if len(rawIn) == 0 {
		rawIn = p.ToolCall.Args
	}
	normIn, _ := normalizeToolInput(rawIn)
	var inputObj any = map[string]any{}
	if len(normIn) > 0 {
		_ = json.Unmarshal(normIn, &inputObj)
	}
	payloadMap := map[string]any{
		"toolName": canonicalPermToolName(toolName, p.ToolCall.Kind),
		"input":    inputObj,
	}
	if _, ruleTool, ruleContent := permissionGrantSpec(p.ToolCall); ruleTool != "" && ruleContent != "" {
		payloadMap["suggestions"] = []map[string]any{
			{
				"type": "addRules",
				"rules": []map[string]any{
					{"toolName": ruleTool, "ruleContent": ruleContent},
				},
			},
		}
	}
	payloadBytes, _ := json.Marshal(payloadMap)

	var itemID domain.ItemID
	if p.ToolCall.ToolCallID != "" {
		if it := m.items["tool:"+p.ToolCall.ToolCallID]; it != nil {
			itemID = it.ID
		}
	}

	reqID := domain.RequestID("agy-req-" + rpcID)
	req := &domain.Request{
		ID:        reqID,
		SessionID: m.session,
		TurnID:    m.turn,
		ItemID:    itemID,
		Kind:      domain.RequestPermission,
		Title:     permTitle(p.ToolCall, toolName),
		Payload:   payloadBytes,
		State:     domain.RequestPending,
	}
	m.requests[reqID] = req
	cp := *req
	return []domain.Event{{SessionID: m.session, Type: domain.EventRequestOpened, Request: &cp}}
}

// notePermissionDecision records denial statistics and clears the pending
// request from mapper state without emitting a duplicate EventRequestResolved
// (Manager.RespondRequest publishes EventRequestResolved itself).
func (m *mapper) notePermissionDecision(reqID domain.RequestID, ans app.RequestAnswer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.requests[reqID]; !ok {
		return
	}
	if !ans.Allow {
		m.denials++
	}
	delete(m.requests, reqID)
}

func (m *mapper) endTurn(res promptResult, turnErr error, stopped bool) []domain.Event {
	m.mu.Lock()
	defer m.mu.Unlock()

	if res.StopReason == "cancelled" {
		stopped = true
	}

	var out []domain.Event
	var assistantTexts []string

	for _, key := range m.order {
		it := m.items[key]
		if it == nil {
			continue
		}
		if it.Kind == domain.ItemAssistantMessage && strings.TrimSpace(it.Text) != "" {
			assistantTexts = append(assistantTexts, it.Text)
		}
		if it.Status.Terminal() {
			continue
		}
		switch {
		case stopped:
			_ = it.SetStatus(domain.ItemStopped)
		case turnErr != nil && (it.Kind == domain.ItemToolCall || it.Kind == domain.ItemCommand || it.Kind == domain.ItemFileChange):
			_ = it.SetStatus(domain.ItemFailed)
		default:
			_ = it.SetStatus(domain.ItemCompleted)
		}
		out = append(out, m.itemEvent(it))
	}

	for id, req := range m.requests {
		req.MarkStale()
		cp := *req
		out = append(out, domain.Event{SessionID: m.session, Type: domain.EventRequestResolved, Request: &cp})
		delete(m.requests, id)
	}

	usage := res.Usage
	if usage.InputTokens == 0 && usage.OutputTokens == 0 {
		usage = m.lastUsage
	}
	m.priorInput += usage.InputTokens
	m.priorOutput += usage.OutputTokens

	tr := &domain.TurnResult{
		Text:              strings.Join(assistantTexts, "\n\n"),
		InputTokens:       usage.InputTokens,
		OutputTokens:      usage.OutputTokens,
		PermissionDenials: m.denials,
		Stopped:           stopped,
	}
	if !stopped && turnErr != nil {
		if isQuotaError(turnErr) {
			tr.InterruptionReason = domain.ExitQuota
			tr.Error = turnErr.Error()
		} else {
			tr.IsError = true
			tr.Error = turnErr.Error()
		}
	}

	out = domain.DetachItems(out)
	out = append(out, domain.Event{
		SessionID: m.session,
		Type:      domain.EventTurnEnded,
		Result:    tr,
	})
	m.turn = ""
	m.activeBlock = map[domain.ItemKind]string{}
	return out
}

func (m *mapper) itemEvent(it *domain.Item) domain.Event {
	return domain.Event{SessionID: m.session, Type: domain.EventItemUpdated, Item: it}
}

func classifyToolKind(acpKind, name string) domain.ItemKind {
	switch strings.ToLower(acpKind) {
	case "execute":
		return domain.ItemCommand
	case "edit":
		return domain.ItemFileChange
	}
	switch strings.ToLower(name) {
	case "run_command", "bash", "shell":
		return domain.ItemCommand
	case "write_file", "edit_file", "write", "edit", "apply_patch":
		return domain.ItemFileChange
	case "invoke_subagent":
		return domain.ItemSubagent
	default:
		return domain.ItemToolCall
	}
}

func canonicalPermToolName(name, acpKind string) string {
	lower := strings.ToLower(name)
	if lower == "write_file" || (acpKind == "edit" && strings.Contains(lower, "write")) {
		return "write"
	}
	if lower == "edit_file" || acpKind == "edit" {
		return "edit"
	}
	return name
}

func permTitle(tc sessionUpdate, fallback string) string {
	if t := strings.TrimSpace(tc.Title); t != "" {
		return t
	}
	return fallback
}

// permissionGrantSpec computes a narrow resource-scoped session grant key so
// approving one command or file never grants blanket tool execution.
func permissionGrantSpec(tc sessionUpdate) (grantKey, ruleTool, ruleContent string) {
	rawIn := tc.RawInput
	if len(rawIn) == 0 {
		rawIn = tc.Args
	}
	var args map[string]any
	_ = json.Unmarshal(rawIn, &args)

	kind := classifyToolKind(tc.Kind, tc.Name)
	switch kind {
	case domain.ItemCommand:
		cmd, _ := args["CommandLine"].(string)
		if cmd == "" {
			cmd, _ = args["command"].(string)
		}
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			return "", "", ""
		}
		return "cmd:" + cmd, "run_command", cmd

	case domain.ItemFileChange:
		path, _ := args["Path"].(string)
		if path == "" {
			path, _ = args["file_path"].(string)
		}
		if path == "" {
			path, _ = args["path"].(string)
		}
		if path == "" && len(tc.Locations) > 0 {
			path = tc.Locations[0].Path
		}
		path = strings.TrimSpace(path)
		if path == "" {
			return "", "", ""
		}
		clean := filepath.Clean(path)
		return "file:" + clean, canonicalPermToolName(tc.Name, tc.Kind), clean

	default:
		name := strings.TrimSpace(tc.Name)
		if name == "" || len(rawIn) == 0 {
			return "", "", ""
		}
		var compacted bytes.Buffer
		if json.Compact(&compacted, rawIn) != nil {
			return "", "", ""
		}
		raw := compacted.String()
		if raw == "" || raw == "{}" || raw == "null" {
			return "", "", ""
		}
		return "tool:" + strings.ToLower(name) + ":" + raw, name, raw
	}
}

// normalizeToolInput enriches Antigravity tool arguments (`CommandLine`, `Path`,
// `Target`, `Replacement`, `Content`, `toolSummary`) with go-chamber's standard
// lowercase keys so RequestCard and chat item views render commands and diffs.
func normalizeToolInput(raw json.RawMessage) (json.RawMessage, string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return raw, ""
	}
	var path string
	if cmd, ok := m["CommandLine"].(string); ok && cmd != "" {
		if _, has := m["command"]; !has {
			m["command"] = cmd
		}
	}
	if summary, ok := m["toolSummary"].(string); ok && summary != "" {
		if _, has := m["description"]; !has {
			m["description"] = summary
		}
	}
	if p, ok := m["Path"].(string); ok && p != "" {
		path = p
		if _, has := m["file_path"]; !has {
			m["file_path"] = p
		}
	} else if p, ok := m["path"].(string); ok && p != "" {
		path = p
	}
	if content, ok := m["Content"].(string); ok {
		if _, has := m["content"]; !has {
			m["content"] = content
		}
	}
	if target, ok := m["Target"].(string); ok {
		if _, has := m["old_string"]; !has {
			m["old_string"] = target
		}
	}
	if repl, ok := m["Replacement"].(string); ok {
		if _, has := m["new_string"]; !has {
			m["new_string"] = repl
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return raw, path
	}
	return b, path
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// buildUnifiedDiff computes a line-level LCS unified diff with 3 context lines
// per hunk so single-line edits in large files render compactly.
func buildUnifiedDiff(oldText, newText string) string {
	if oldText == newText {
		return ""
	}
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)
	if len(oldLines) == 0 && len(newLines) == 0 {
		return ""
	}

	var ops []diffOp
	const maxCells = 400_000
	if len(oldLines)*len(newLines) > maxCells {
		for _, l := range oldLines {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range newLines {
			ops = append(ops, diffOp{'+', l})
		}
	} else {
		n, m := len(oldLines), len(newLines)
		dp := make([]int, (n+1)*(m+1))
		stride := m + 1
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if oldLines[i] == newLines[j] {
					dp[i*stride+j] = dp[(i+1)*stride+(j+1)] + 1
				} else {
					a := dp[(i+1)*stride+j]
					b := dp[i*stride+(j+1)]
					if a >= b {
						dp[i*stride+j] = a
					} else {
						dp[i*stride+j] = b
					}
				}
			}
		}
		i, j := 0, 0
		for i < n && j < m {
			if oldLines[i] == newLines[j] {
				ops = append(ops, diffOp{' ', oldLines[i]})
				i++
				j++
			} else if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
				ops = append(ops, diffOp{'-', oldLines[i]})
				i++
			} else {
				ops = append(ops, diffOp{'+', newLines[j]})
				j++
			}
		}
		for ; i < n; i++ {
			ops = append(ops, diffOp{'-', oldLines[i]})
		}
		for ; j < m; j++ {
			ops = append(ops, diffOp{'+', newLines[j]})
		}
	}

	const ctxRadius = 3
	type span struct{ start, end int }
	var changes []int
	for idx, op := range ops {
		if op.kind != ' ' {
			changes = append(changes, idx)
		}
	}
	if len(changes) == 0 {
		return ""
	}
	var hunks []span
	for _, idx := range changes {
		s := max(0, idx-ctxRadius)
		e := min(len(ops), idx+ctxRadius+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = max(hunks[len(hunks)-1].end, e)
		} else {
			hunks = append(hunks, span{s, e})
		}
	}

	// Precompute 1-based line coordinates before each op.
	oldPos := make([]int, len(ops)+1)
	newPos := make([]int, len(ops)+1)
	oLine, nLine := 1, 1
	for idx, op := range ops {
		oldPos[idx] = oLine
		newPos[idx] = nLine
		if op.kind != '+' {
			oLine++
		}
		if op.kind != '-' {
			nLine++
		}
	}
	oldPos[len(ops)] = oLine
	newPos[len(ops)] = nLine

	var b strings.Builder
	for _, h := range hunks {
		oCount, nCount := 0, 0
		for _, op := range ops[h.start:h.end] {
			if op.kind != '+' {
				oCount++
			}
			if op.kind != '-' {
				nCount++
			}
		}
		oStart := oldPos[h.start]
		if oCount == 0 {
			oStart = 0
		}
		nStart := newPos[h.start]
		if nCount == 0 {
			nStart = 0
		}
		_, _ = fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oStart, oCount, nStart, nCount)
		for _, op := range ops[h.start:h.end] {
			b.WriteByte(op.kind)
			b.WriteString(op.text)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
