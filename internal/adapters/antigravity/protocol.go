// Package antigravity runs the stock Google Antigravity CLI (`agy`) over its
// official Agent Client Protocol (`agy acp` NDJSON JSON-RPC 2.0 over stdio),
// plus `agy usage --json` and `agy models`, using the CLI's own login without
// reading or storing user OAuth tokens.
package antigravity

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const acpProtocolVersion = 1

var (
	ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	http429RE    = regexp.MustCompile(`(?i)\b(http|status|code|error)\s*[:=]?\s*429\b`)
)

var canonicalEfforts = []string{"none", "low", "medium", "high", "xhigh", "max"}

type initParams struct {
	ProtocolVersion    int            `json:"protocolVersion"`
	ClientInfo         clientInfo     `json:"clientInfo"`
	ClientCapabilities map[string]any `json:"clientCapabilities"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type initResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentInfo         clientInfo        `json:"agentInfo"`
	AgentCapabilities agentCapabilities `json:"agentCapabilities"`
}

type agentCapabilities struct {
	LoadSession        bool `json:"loadSession"`
	PromptCapabilities struct {
		Image bool `json:"image"`
	} `json:"promptCapabilities"`
	SessionCapabilities struct {
		Fork *struct{} `json:"fork"`
		Load *struct{} `json:"load"`
	} `json:"sessionCapabilities"`
}

type sessionNewParams struct {
	Cwd        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

type sessionLoadParams struct {
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

type sessionForkParams struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
}

type sessionResult struct {
	SessionID string `json:"sessionId"`
	Models    struct {
		AvailableModels []struct {
			ModelID string `json:"modelId"`
			Name    string `json:"name"`
		} `json:"availableModels"`
		CurrentModelID string `json:"currentModelId"`
	} `json:"models"`
	Modes struct {
		CurrentModeID  string `json:"currentModeId"`
		AvailableModes []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModes"`
	} `json:"modes"`
	ConfigOptions []configOption `json:"configOptions"`
	Meta          struct {
		Antigravity struct {
			Tier struct {
				Name string `json:"name"`
				ID   string `json:"id"`
			} `json:"tier"`
		} `json:"antigravity"`
	} `json:"_meta"`
}

func (r sessionResult) planName() string {
	return strings.TrimSpace(r.Meta.Antigravity.Tier.Name)
}

func (r sessionResult) selectedSettings() (model, effort, mode string) {
	for _, opt := range r.ConfigOptions {
		switch opt.ID {
		case "model":
			model = opt.CurrentValue
		case "thought_level":
			effort = opt.CurrentValue
		case "mode":
			mode = opt.CurrentValue
		}
	}
	if model == "" && r.Models.CurrentModelID != "" {
		model, effort = splitModelAndEffort(r.Models.CurrentModelID, effort)
	}
	if mode == "" {
		mode = r.Modes.CurrentModeID
	}
	return model, effort, mode
}

type configOption struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Category     string               `json:"category"`
	Type         string               `json:"type"`
	CurrentValue string               `json:"currentValue"`
	Options      []configOptionChoice `json:"options"`
}

type configOptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type setConfigParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type setConfigResult struct {
	ConfigOptions []configOption `json:"configOptions"`
}

type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type turnUsage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CachedReadTokens int64 `json:"cachedReadTokens"`
	ThoughtTokens    int64 `json:"thoughtTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}

type promptResult struct {
	StopReason string    `json:"stopReason"`
	Usage      turnUsage `json:"usage"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type updateParams struct {
	SessionID string        `json:"sessionId"`
	Update    sessionUpdate `json:"update"`
}

type sessionUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	MessageID     string          `json:"messageId,omitempty"`
	Title         string          `json:"title,omitempty"`
	Content       rawOrSlice      `json:"content,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Name          string          `json:"name,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Status        string          `json:"status,omitempty"`
	Args          json.RawMessage `json:"args,omitempty"`
	RawInput      json.RawMessage `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage `json:"rawOutput,omitempty"`
	Locations     []struct {
		Path string `json:"path"`
	} `json:"locations,omitempty"`
	Entries []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries,omitempty"`
	AvailableCommands []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"availableCommands,omitempty"`
	ConfigOptions []configOption `json:"configOptions,omitempty"`
	Used          int64          `json:"used,omitempty"`
	Size          int64          `json:"size,omitempty"`
	Meta          struct {
		Antigravity struct {
			TurnUsage *turnUsage `json:"turnUsage,omitempty"`
		} `json:"antigravity"`
	} `json:"_meta,omitempty"`
}

// rawOrSlice handles ACP's polymorphic `content`: a single contentBlock on
// message/thought chunks or an array of toolContent items on tool_call updates.
type rawOrSlice json.RawMessage

func (r rawOrSlice) MarshalJSON() ([]byte, error) {
	if len(r) == 0 {
		return []byte("null"), nil
	}
	return []byte(r), nil
}

func (r *rawOrSlice) UnmarshalJSON(data []byte) error {
	*r = append((*r)[:0], data...)
	return nil
}

func (r rawOrSlice) singleBlock() (contentBlock, bool) {
	trimmed := strings.TrimSpace(string(r))
	if trimmed == "" || trimmed[0] != '{' {
		return contentBlock{}, false
	}
	var b contentBlock
	if json.Unmarshal([]byte(trimmed), &b) != nil {
		return contentBlock{}, false
	}
	return b, true
}

type toolContent struct {
	Type    string       `json:"type"`
	Path    string       `json:"path,omitempty"`
	OldText string       `json:"oldText,omitempty"`
	NewText string       `json:"newText,omitempty"`
	Content contentBlock `json:"content,omitempty"`
}

func (r rawOrSlice) toolContents() []toolContent {
	trimmed := strings.TrimSpace(string(r))
	if trimmed == "" || trimmed[0] != '[' {
		return nil
	}
	var list []toolContent
	if json.Unmarshal([]byte(trimmed), &list) != nil {
		return nil
	}
	return list
}

type permRequestParams struct {
	SessionID string        `json:"sessionId"`
	ToolCall  sessionUpdate `json:"toolCall"`
	Options   []permOption  `json:"options"`
}

type permOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type permResponse struct {
	Outcome permOutcome `json:"outcome"`
}

type permOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

func hasRPCID(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

func canonicalRPCID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	var unquoted string
	if json.Unmarshal([]byte(s), &unquoted) == nil {
		return unquoted
	}
	return s
}

func parseUsageJSON(raw []byte, now time.Time) (domain.QuotaSnapshot, error) {
	var payload struct {
		Status  string `json:"status"`
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						ID                string  `json:"id"`
						Name              string  `json:"name"`
						Window            string  `json:"window"`
						RemainingFraction float64 `json:"remaining_fraction"`
						ResetTime         string  `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return domain.QuotaSnapshot{}, fmt.Errorf("parse agy usage json: %w", err)
	}
	if payload.Status != "SUCCESS" {
		return domain.QuotaSnapshot{}, fmt.Errorf("agy usage returned status %q", payload.Status)
	}
	snap := domain.QuotaSnapshot{
		Agent:     domain.AgentAntigravity,
		UpdatedAt: now,
	}
	for _, g := range payload.Command.Data.Groups {
		groupLabel := shortQuotaGroup(g.Name)
		for _, b := range g.Buckets {
			rem := math.Max(0, math.Min(1, b.RemainingFraction))
			used := math.Max(0, math.Min(100, (1.0-rem)*100.0))
			win := domain.QuotaWindow{
				Name:    formatQuotaWindowName(groupLabel, b.Window, b.Name),
				UsedPct: used,
			}
			if ts := strings.TrimSpace(b.ResetTime); ts != "" {
				if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
					win.ResetsAt = parsed
				}
			}
			if rem <= 0 {
				snap.Reached = true
			}
			snap.Windows = append(snap.Windows, win)
		}
	}
	if len(snap.Windows) == 0 {
		return domain.QuotaSnapshot{}, errors.New("agy usage reported no quota buckets")
	}
	return snap, nil
}

func shortQuotaGroup(name string) string {
	trimmed := strings.TrimSpace(name)
	switch {
	case strings.EqualFold(trimmed, "Gemini Models"):
		return "Gemini"
	case strings.EqualFold(trimmed, "Claude and GPT models"):
		return "Claude & GPT"
	case strings.EqualFold(trimmed, "Gemini Teams Quota"):
		return "Team Quota"
	default:
		return trimmed
	}
}

func formatQuotaWindowName(group, window, bucketName string) string {
	w := strings.TrimSpace(window)
	switch w {
	case "5h", "weekly":
		if group != "" {
			return group + " · " + w
		}
		return w
	case "", "shared":
		if group != "" {
			return group
		}
		if strings.TrimSpace(bucketName) != "" {
			return strings.TrimSpace(bucketName)
		}
		return "quota"
	default:
		if group != "" {
			return group + " · " + w
		}
		return w
	}
}

func splitModelAndEffort(model, effort string) (string, string) {
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)
	if model == "" {
		return "", effort
	}
	if strings.HasPrefix(model, "gemini-pro-orchestrator") {
		return model, effort
	}
	for _, e := range canonicalEfforts {
		suffix := "-" + e
		if strings.HasSuffix(model, suffix) {
			base := strings.TrimSuffix(model, suffix)
			if base != "" {
				if effort == "" {
					effort = e
				}
				return base, effort
			}
		}
	}
	return model, effort
}

func stripEffortDisplaySuffix(name string) string {
	name = strings.TrimSpace(name)
	for _, tag := range []string{" (Low)", " (Medium)", " (High)", " (XHigh)", " (Extra)", " (Max)", " (None)"} {
		if strings.HasSuffix(name, tag) {
			return strings.TrimSpace(strings.TrimSuffix(name, tag))
		}
	}
	return name
}

func contextWindowForModel(id string) int {
	if strings.HasPrefix(id, "claude-") {
		return 200_000
	}
	return 1_048_576
}

func providerForModel(id string) string {
	if strings.HasPrefix(id, "claude-") {
		return "anthropic"
	}
	return "google"
}

func parseModelsCLI(raw string, now time.Time) []app.ModelInfo {
	type familyAcc struct {
		id      string
		name    string
		efforts []string
	}
	var order []string
	families := map[string]*familyAcc{}

	for _, rawLine := range strings.Split(raw, "\n") {
		line := ansiEscapeRE.ReplaceAllString(rawLine, "")
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "Fetching") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		rawID := fields[0]
		if !isPlausibleModelID(rawID) {
			continue
		}
		rawName := strings.TrimSpace(strings.TrimPrefix(line, rawID))
		baseID, eff := splitModelAndEffort(rawID, "")
		acc, ok := families[baseID]
		if !ok {
			acc = &familyAcc{id: baseID, name: stripEffortDisplaySuffix(rawName)}
			families[baseID] = acc
			order = append(order, baseID)
		}
		if eff != "" && !slices.Contains(acc.efforts, eff) {
			acc.efforts = append(acc.efforts, eff)
		}
	}

	out := make([]app.ModelInfo, 0, len(order))
	images := true
	for i, id := range order {
		acc := families[id]
		efforts := sortEfforts(acc.efforts)
		defEffort := ""
		if slices.Contains(efforts, "high") {
			defEffort = "high"
		} else if len(efforts) > 0 {
			defEffort = efforts[len(efforts)-1]
		}
		out = append(out, app.ModelInfo{
			ID:               acc.id,
			Name:             acc.name,
			Provider:         providerForModel(acc.id),
			ContextWindow:    contextWindowForModel(acc.id),
			Images:           &images,
			StructuredOutput: true,
			Efforts:          efforts,
			DefaultEffort:    defEffort,
			Default:          i == 0,
			CatalogUpdatedAt: now,
		})
	}
	return out
}

func isPlausibleModelID(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':' || r == '/' {
			continue
		}
		return false
	}
	return strings.ContainsRune(s, '-')
}

func sortEfforts(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, c := range canonicalEfforts {
		if slices.Contains(in, c) {
			out = append(out, c)
		}
	}
	for _, extra := range in {
		if !slices.Contains(out, extra) {
			out = append(out, extra)
		}
	}
	return out
}

func parseModelsFromSession(res sessionResult, now time.Time) []app.ModelInfo {
	defModel, defEffort, _ := res.selectedSettings()
	effortsByBase := map[string][]string{}
	for _, variant := range res.Models.AvailableModels {
		base, eff := splitModelAndEffort(variant.ModelID, "")
		if eff != "" && !slices.Contains(effortsByBase[base], eff) {
			effortsByBase[base] = append(effortsByBase[base], eff)
		}
	}

	var modelOpt, thoughtOpt *configOption
	for i := range res.ConfigOptions {
		switch res.ConfigOptions[i].ID {
		case "model":
			modelOpt = &res.ConfigOptions[i]
		case "thought_level":
			thoughtOpt = &res.ConfigOptions[i]
		}
	}

	var fallbackEfforts []string
	if thoughtOpt != nil {
		for _, ch := range thoughtOpt.Options {
			fallbackEfforts = append(fallbackEfforts, ch.Value)
		}
	}

	images := true
	if modelOpt != nil && len(modelOpt.Options) > 0 {
		out := make([]app.ModelInfo, 0, len(modelOpt.Options))
		for _, ch := range modelOpt.Options {
			var efforts []string
			if len(res.Models.AvailableModels) > 0 {
				efforts = sortEfforts(effortsByBase[ch.Value])
			} else if !strings.HasPrefix(ch.Value, "gemini-pro-orchestrator") {
				efforts = sortEfforts(fallbackEfforts)
			}
			mDefEffort := ""
			if len(efforts) > 0 {
				if defEffort != "" && slices.Contains(efforts, defEffort) {
					mDefEffort = defEffort
				} else if slices.Contains(efforts, "high") {
					mDefEffort = "high"
				} else {
					mDefEffort = efforts[len(efforts)-1]
				}
			}
			out = append(out, app.ModelInfo{
				ID:               ch.Value,
				Name:             ch.Name,
				Description:      ch.Description,
				Provider:         providerForModel(ch.Value),
				ContextWindow:    contextWindowForModel(ch.Value),
				Images:           &images,
				StructuredOutput: true,
				Efforts:          efforts,
				DefaultEffort:    mDefEffort,
				Default:          ch.Value == defModel,
				CatalogUpdatedAt: now,
			})
		}
		return out
	}

	// Fallback if configOptions was omitted: collapse res.Models.AvailableModels.
	var rows strings.Builder
	for _, m := range res.Models.AvailableModels {
		rows.WriteString(m.ModelID)
		rows.WriteString("  ")
		rows.WriteString(m.Name)
		rows.WriteByte('\n')
	}
	parsed := parseModelsCLI(rows.String(), now)
	for i := range parsed {
		parsed[i].Default = parsed[i].ID == defModel
	}
	return parsed
}

func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{
		"resource exhausted",
		"resource_exhausted",
		"quota",
		"rate limit",
		"rate_limit",
		"too many requests",
		"spending limit",
		"out of prepaid ai credits",
	} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return http429RE.MatchString(msg)
}
