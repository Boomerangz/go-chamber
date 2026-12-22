package antigravity

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestGoldenUsagePersonalAndWorkspace(t *testing.T) {
	now := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

	rawPersonal, err := os.ReadFile(filepath.Join("testdata", "usage-personal.json"))
	if err != nil {
		t.Fatal(err)
	}
	personal, err := parseUsageJSON(rawPersonal, now)
	if err != nil {
		t.Fatalf("parseUsageJSON personal: %v", err)
	}
	if err := personal.Validate(); err != nil {
		t.Fatalf("personal.Validate: %v", err)
	}
	if personal.Agent != domain.AgentAntigravity || len(personal.Windows) != 4 {
		t.Fatalf("personal = %+v", personal)
	}
	byName := map[string]domain.QuotaWindow{}
	for _, w := range personal.Windows {
		byName[w.Name] = w
	}
	gemWeekly, ok := byName["Gemini · weekly"]
	if !ok || math.Abs(gemWeekly.UsedPct-63.566) > 0.1 || gemWeekly.ResetsAt.IsZero() {
		t.Fatalf("Gemini weekly = %+v", gemWeekly)
	}
	gem5h, ok := byName["Gemini · 5h"]
	if !ok || math.Abs(gem5h.UsedPct-4.215) > 0.1 || gem5h.ResetsAt.IsZero() {
		t.Fatalf("Gemini 5h = %+v", gem5h)
	}
	thirdParty, ok := byName["Claude & GPT · weekly"]
	if !ok || thirdParty.UsedPct != 0 || !thirdParty.ResetsAt.IsZero() {
		t.Fatalf("3p weekly = %+v", thirdParty)
	}

	rawWorkspace, err := os.ReadFile(filepath.Join("testdata", "usage-workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := parseUsageJSON(rawWorkspace, now)
	if err != nil {
		t.Fatalf("parseUsageJSON workspace: %v", err)
	}
	if err := workspace.Validate(); err != nil {
		t.Fatalf("workspace.Validate: %v", err)
	}
	if len(workspace.Windows) != 1 || math.Abs(workspace.Windows[0].UsedPct-28) > 0.1 || !workspace.Windows[0].ResetsAt.IsZero() {
		t.Fatalf("workspace = %+v", workspace)
	}
}

func TestGoldenModelsFromCLIAndACP(t *testing.T) {
	rawCLI, err := os.ReadFile(filepath.Join("testdata", "models.txt"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)
	cliModels := parseModelsCLI(string(rawCLI), now)
	if len(cliModels) != 8 {
		t.Fatalf("expected 8 collapsed families from models.txt, got %d: %+v", len(cliModels), cliModels)
	}
	byID := map[string]app.ModelInfo{}
	for _, m := range cliModels {
		byID[m.ID] = m
	}
	neon := byID["gemini-4-neon"]
	if neon.Name != "Gemini Neon" || !slices.Equal(neon.Efforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("neon = %+v", neon)
	}
	carbon := byID["gemini-4-carbon"]
	if carbon.Name != "Gemini Carbon" || !slices.Equal(carbon.Efforts, []string{"low", "medium", "high"}) {
		t.Fatalf("carbon = %+v", carbon)
	}
	orch := byID["gemini-pro-orchestrator-neon"]
	if orch.Name != "Orchestrator (Neon)" || len(orch.Efforts) != 0 {
		t.Fatalf("orchestrator = %+v", orch)
	}

	// Verify ACP session/new model extraction matches and marks default model + effort.
	lines := readFixtureLines(t, "acp-session.jsonl")
	var sessFrame struct {
		Result sessionResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &sessFrame); err != nil {
		t.Fatal(err)
	}
	acpModels := parseModelsFromSession(sessFrame.Result, now)
	if len(acpModels) != 8 {
		t.Fatalf("acpModels = %+v", acpModels)
	}
	if !acpModels[0].Default || acpModels[0].ID != "gemini-4-neon" || acpModels[0].DefaultEffort != "high" {
		t.Fatalf("default model = %+v", acpModels[0])
	}
	if sessFrame.Result.planName() != "Google AI Ultra" {
		t.Fatalf("planName = %q", sessFrame.Result.planName())
	}
}

func TestGoldenACPSessionTranscriptMapping(t *testing.T) {
	lines := readFixtureLines(t, "acp-session.jsonl")
	m := newMapper("sess-1")
	var events []domain.Event
	events = append(events, m.beginTurn("turn-1")...)

	var promptRes promptResult
	for _, line := range lines[2:] {
		var envelope struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &envelope); err != nil {
			t.Fatal(err)
		}
		switch envelope.Method {
		case "session/update":
			var up updateParams
			if err := json.Unmarshal(envelope.Params, &up); err != nil {
				t.Fatal(err)
			}
			events = append(events, m.handleUpdate(up.Update, false)...)
		case "session/request_permission":
			var pr permRequestParams
			if err := json.Unmarshal(envelope.Params, &pr); err != nil {
				t.Fatal(err)
			}
			reqID := canonicalRPCID(envelope.ID)
			opened := m.openPermission(reqID, pr)
			events = append(events, opened...)
			m.notePermissionDecision(domain.RequestID("agy-req-"+reqID), app.RequestAnswer{Allow: false, Message: "no"})
		default:
			if len(envelope.Result) > 0 {
				if err := json.Unmarshal(envelope.Result, &promptRes); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	events = append(events, m.endTurn(promptRes, nil, false)...)

	var (
		sawTitle     string
		sawReasoning string
		sawAssistant string
		sawFileDiff  string
		sawCmd       string
		sawReqOpen   bool
		sawReqClose  bool
		sawUsage     bool
		turnEnd      *domain.TurnResult
	)
	for _, ev := range events {
		if err := ev.Valid(); err != nil {
			t.Fatalf("invalid event %+v: %v", ev, err)
		}
		switch ev.Type {
		case domain.EventTitle:
			sawTitle = ev.Title
		case domain.EventRequestOpened:
			sawReqOpen = true
			if got := ev.Request.Gist(); got != "uname -s" {
				t.Fatalf("request gist = %q, want uname -s", got)
			}
		case domain.EventRequestResolved:
			sawReqClose = true
		case domain.EventUsage:
			sawUsage = ev.Usage.TotalTokens > 0
		case domain.EventItemUpdated:
			switch ev.Item.Kind {
			case domain.ItemReasoning:
				if ev.Item.Status == domain.ItemCompleted {
					sawReasoning = ev.Item.Text
				}
			case domain.ItemAssistantMessage:
				if ev.Item.Status == domain.ItemCompleted {
					sawAssistant = ev.Item.Text
				}
			case domain.ItemFileChange:
				if ev.Item.Status == domain.ItemCompleted {
					sawFileDiff = ev.Item.Diff
				}
			case domain.ItemCommand:
				if ev.Item.Status == domain.ItemFailed {
					sawCmd = ev.Item.Text
				}
			}
		case domain.EventTurnEnded:
			turnEnd = ev.Result
		}
	}

	if sawTitle != "Create Probe File and Check Kernel" {
		t.Fatalf("title = %q", sawTitle)
	}
	if sawReasoning != "Writing probe.txt first, then checking uname." {
		t.Fatalf("reasoning = %q", sawReasoning)
	}
	if sawAssistant != "Created probe.txt; skipped uname after denial." {
		t.Fatalf("assistant = %q", sawAssistant)
	}
	if !strings.Contains(sawFileDiff, "+hello") {
		t.Fatalf("file diff = %q", sawFileDiff)
	}
	if !strings.Contains(sawCmd, "user denied permission") {
		t.Fatalf("cmd output = %q", sawCmd)
	}
	if !sawReqOpen || !sawUsage {
		t.Fatalf("open=%v usage=%v", sawReqOpen, sawUsage)
	}
	if sawReqClose {
		t.Fatal("adapter must not emit duplicate EventRequestResolved when Manager resolves requests")
	}
	if turnEnd == nil || turnEnd.InputTokens != 4532 || turnEnd.OutputTokens != 224 || turnEnd.IsError {
		t.Fatalf("turnEnd = %+v", turnEnd)
	}
	if len(m.commands()) != 4 {
		t.Fatalf("commands = %+v", m.commands())
	}
}

func TestGoldenACPLoadSuppressesReplayedItems(t *testing.T) {
	lines := readFixtureLines(t, "acp-load.jsonl")
	m := newMapper("sess-1")
	for _, line := range lines {
		var envelope struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Method == "session/update" {
			var up updateParams
			if err := json.Unmarshal(envelope.Params, &up); err != nil {
				t.Fatal(err)
			}
			if evs := m.handleUpdate(up.Update, true); len(evs) != 0 {
				t.Fatalf("session/load replay emitted duplicate events: %+v", evs)
			}
		}
	}
}

func readFixtureLines(t *testing.T, name string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}
