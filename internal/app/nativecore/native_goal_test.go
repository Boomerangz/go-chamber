package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeGoalCommandStartsReservedObjectiveWithBudget(t *testing.T) {
	ctx := context.Background()
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "done"}, Usage: domain.ModelUsage{Input: 7, Output: 2}}, nil
	})
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "n"},
		Model: model, Repo: repo, Tools: &nativeTestTools{}})
	defer func() { _ = r.Close() }()
	if err := r.SendGoal(ctx, "turn", app.GoalCommand{Kind: "set", Objective: "clear", Budget: 4}, nil); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	saved, err := repo.LoadConversation(ctx, "n")
	if err != nil || saved.Goal == nil || saved.Goal.Objective != "clear" || saved.Goal.Status != domain.GoalBudgetLimited ||
		saved.Goal.TokenBudget != 4 || saved.Goal.TokensUsed != 9 {
		t.Fatalf("saved goal %+v, %v", saved.Goal, err)
	}
}

// goalModel answers agent steps and audits from separate scripts, as the
// runtime sends both through one client.
type goalModel struct {
	mu      sync.Mutex
	agent   []domain.ModelRequest
	audits  []domain.ModelRequest
	reply   func(n int, req domain.ModelRequest) (domain.ModelResult, error)
	verdict func(n int) (string, error)
}

func (m *goalModel) Stream(ctx context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	m.mu.Lock()
	audit := req.Instructions == goalAuditInstructions
	if audit {
		m.audits = append(m.audits, req)
	} else {
		m.agent = append(m.agent, req)
	}
	n := len(m.agent)
	if audit {
		n = len(m.audits)
	}
	m.mu.Unlock()
	if audit {
		text, err := m.verdict(n)
		return domain.ModelResult{Message: domain.ModelMessage{Text: text}, Usage: domain.ModelUsage{Input: 5, Output: 5}}, err
	}
	if m.reply != nil {
		return m.reply(n, req)
	}
	return domain.ModelResult{Message: domain.ModelMessage{Text: "step done"}, Usage: domain.ModelUsage{Input: 70, Output: 30}}, nil
}

func goalRun(t *testing.T, model *goalModel, texts ...string) (*NativeRuntime, *nativeMemory, []domain.Event) {
	t.Helper()
	repo := &nativeMemory{}
	r := nativeTestRuntime(t, model, &nativeTestTools{}, repo)
	var events []domain.Event
	for i, text := range texts {
		if err := r.Send(context.Background(), domain.TurnID("turn"+string(rune('a'+i))), text); err != nil {
			t.Fatal(err)
		}
		events = append(events, nativeEnd(t, r)...)
	}
	return r, repo, events
}

func savedGoal(t *testing.T, repo *nativeMemory) *domain.Goal {
	t.Helper()
	saved, _ := repo.LoadConversation(context.Background(), "native")
	return saved.Goal
}

// reportedGoal is the last goal state the runtime published; reported is
// false when it never published one.
func reportedGoal(events []domain.Event) (goal *domain.Goal, reported bool) {
	for _, ev := range events {
		if ev.Type == domain.EventGoal {
			goal, reported = ev.Goal, true
		}
	}
	return goal, reported
}

func notices(events []domain.Event) string {
	var b strings.Builder
	for _, ev := range events {
		if ev.Type == domain.EventItemUpdated && ev.Item.Kind == domain.ItemAssistantMessage && ev.Item.Status == domain.ItemCompleted {
			b.WriteString(ev.Item.Text + "\n")
		}
	}
	return b.String()
}

type retryMeterRepo struct {
	NativeUsageRepo
	total NativeUsageTotals
}

func (m *retryMeterRepo) RecordNativeUsage(_ context.Context, row NativeUsageBucket) error {
	m.total = m.total.add(row.NativeUsageTotals)
	return nil
}

func TestGoalRetryResetsDisplayAndChargesBudget(t *testing.T) {
	for _, budget := range []int64{5, 12} {
		repo := &nativeMemory{}
		continued := false
		model := nativeModelFunc(func(_ context.Context, _ domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
			if err := emit(domain.ModelDelta{Text: "discard", Reasoning: "draft"}); err != nil {
				return domain.ModelResult{}, err
			}
			spent := domain.ModelUsage{Input: 5}
			if err := emit(domain.ModelDelta{Retry: &spent}); err != nil {
				return domain.ModelResult{Usage: spent}, err
			}
			continued = true
			if err := emit(domain.ModelDelta{Text: "fresh"}); err != nil {
				return domain.ModelResult{}, err
			}
			return domain.ModelResult{Message: domain.ModelMessage{Text: "fresh"}, Usage: domain.ModelUsage{Input: 7}}, nil
		})
		meter := &retryMeterRepo{}
		r := nativeTestRuntime(t, NewNativeUsage(meter, time.Now, nil).Meter(model), &nativeTestTools{}, repo)
		r.cfg.Conversation.Model = "codex:test"
		if err := r.SendGoal(t.Context(), "t", app.GoalCommand{Kind: "set", Objective: "check", Budget: budget}, nil); err != nil {
			t.Fatal(err)
		}
		events := nativeEnd(t, r)
		for i, ev := range events {
			if ev.Delta != nil && ev.Delta.Text == "fresh" {
				for _, item := range domain.Fold(events[:i+1]).Items() {
					if strings.Contains(item.Text, "discard") || item.Text == "draft" {
						t.Fatalf("stale display: %q", item.Text)
					}
				}
			}
		}
		saved, _ := repo.LoadConversation(t.Context(), "native")
		if continued != (budget > 5) || saved.Goal.Status != domain.GoalBudgetLimited || saved.Goal.TokensUsed != budget || saved.Usage.InputTokens != budget {
			t.Fatalf("budget=%d continued=%v goal=%+v usage=%+v", budget, continued, saved.Goal, saved.Usage)
		}
		result := events[len(events)-1].Result
		if result.IsError || result.InputTokens != budget || meter.total.InputTokens != budget || meter.total.Requests != int64(saved.Usage.Requests) {
			t.Errorf("budget=%d result=%+v meter=%+v", budget, result, meter.total)
		}
	}
}

func TestGoalRetryPolicyOnlyWhileActive(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) {
		return `{"verdict":"complete","note":"done"}`, nil
	}}
	goalRun(t, model, "ordinary", "/goal check", "follow-up")
	if len(model.agent) != 3 || len(model.audits) != 1 || model.agent[0].GoalActive || !model.agent[1].GoalActive || !model.audits[0].GoalActive || model.agent[2].GoalActive {
		t.Fatal("only active goal requests and their audits should keep retrying")
	}
}

func TestGoalContinuesInOneTurnUntilTheAuditConfirms(t *testing.T) {
	model := &goalModel{verdict: func(n int) (string, error) {
		if n == 1 {
			return "```json\n{\"verdict\":\"continue\",\"note\":\"tests still red\"}\n```", nil
		}
		return `{"verdict":"complete","note":"tests green"}`, nil
	}}
	_, repo, events := goalRun(t, model, "/goal make <tests> green")
	if len(model.agent) != 2 || len(model.audits) != 2 {
		t.Fatalf("agent steps %d, audits %d", len(model.agent), len(model.audits))
	}
	first := model.agent[0].Messages[0].Text
	if strings.Contains(first, "/goal") || !strings.Contains(first, "make &lt;tests&gt; green") {
		t.Fatalf("kickoff prompt: %s", first)
	}
	last := model.agent[1].Messages
	if next := last[len(last)-1]; next.Role != "user" || !strings.Contains(next.Text, "Continuations used: 1 of 20") {
		t.Fatalf("continuation prompt: %+v", next)
	}
	if audit := model.audits[0]; len(audit.Tools) != 0 || len(audit.Messages) != 1 || !strings.Contains(audit.Messages[0].Text, "step done") || !strings.Contains(audit.Messages[0].Text, "make <tests> green") {
		t.Fatalf("audit request: %+v", audit)
	}
	ended := 0
	for _, ev := range events {
		if ev.Type == domain.EventTurnEnded {
			ended++
			if ev.Result.IsError || ev.Result.InputTokens != 140 {
				t.Fatalf("result %+v", ev.Result)
			}
		}
	}
	g := savedGoal(t, repo)
	if ended != 1 || g.Status != domain.GoalComplete || g.TurnsUsed != 1 || g.TokensUsed != 220 || g.Note != "tests green" {
		t.Fatalf("ended %d goal %+v", ended, g)
	}
	if seen, ok := reportedGoal(events); !ok || seen == nil || seen.Status != domain.GoalComplete || seen.TokensUsed != 220 {
		t.Fatalf("session not told the final goal state: %+v", seen)
	}
	if shown := notices(events); !strings.Contains(shown, "Goal set") || !strings.Contains(shown, "tests still red") || !strings.Contains(shown, "Goal complete") {
		t.Fatalf("notices: %s", shown)
	}
}

func TestGoalPausesWhenTheTurnIsStoppedOrFails(t *testing.T) {
	started := make(chan struct{})
	model := &goalModel{reply: func(_ int, _ domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{}, errors.New("provider down")
	}}
	_, repo, events := goalRun(t, model, "/goal ship")
	if g := savedGoal(t, repo); g.Status != domain.GoalPaused || !strings.Contains(g.Note, "provider down") || len(model.audits) != 0 {
		t.Fatalf("failed turn left %+v, audits %d", g, len(model.audits))
	}
	if seen, _ := reportedGoal(events); seen == nil || seen.Status != domain.GoalPaused {
		t.Fatalf("session not told about the pause: %+v", seen)
	}
	if !strings.Contains(notices(events), "Goal paused") {
		t.Fatal("pause not shown")
	}

	repo = &nativeMemory{}
	r := nativeTestRuntime(t, nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, e func(domain.ModelDelta) error) (domain.ModelResult, error) {
		close(started)
		<-ctx.Done()
		return domain.ModelResult{}, ctx.Err()
	}), &nativeTestTools{}, repo)
	if err := r.Send(context.Background(), "turn", "/goal ship"); err != nil {
		t.Fatal(err)
	}
	<-started
	_ = r.Interrupt(context.Background())
	nativeEnd(t, r)
	if g := savedGoal(t, repo); g.Status != domain.GoalPaused || g.Note != "stopped by the user" {
		t.Fatalf("stopped turn left %+v", g)
	}
}

func TestGoalStopsAtItsBudgetAndTurnCapWithoutAnAuditVerdict(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) { return `{"verdict":"continue","note":""}`, nil }}
	_, repo, _ := goalRun(t, model, "/goal ship")
	if g := savedGoal(t, repo); g.Status != domain.GoalPaused || g.TurnsUsed != domain.GoalMaxAutoTurns || len(model.agent) != domain.GoalMaxAutoTurns+1 {
		t.Fatalf("turn cap: %+v after %d steps", g, len(model.agent))
	}

	model = &goalModel{verdict: func(int) (string, error) { return `{"verdict":"continue","note":""}`, nil }}
	model.reply = func(n int, _ domain.ModelRequest) (domain.ModelResult, error) {
		if n == 1 {
			return domain.ModelResult{}, errors.New("provider down")
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "step done"}, Usage: domain.ModelUsage{Input: 70, Output: 30}}, nil
	}
	_, repo, events := goalRun(t, model, "/goal ship", "/goal budget 150", "/goal resume")
	g := savedGoal(t, repo)
	if g.Status != domain.GoalBudgetLimited || g.TokensUsed != 210 || len(model.audits) != 1 {
		t.Fatalf("budget: %+v after %d audits", g, len(model.audits))
	}
	if !strings.Contains(notices(events), "Goal budgetLimited") {
		t.Fatal("budget stop not shown")
	}
}

func TestGoalChargesToolStepsAndCompactionBeforeContinuing(t *testing.T) {
	for _, compact := range []bool{false, true} {
		name := "tool steps"
		if compact {
			name = "compaction"
		}
		t.Run(name, func(t *testing.T) {
			model := &goalModel{
				verdict: func(int) (string, error) { return "", errors.New("budget should prevent audit") },
				reply: func(_ int, req domain.ModelRequest) (domain.ModelResult, error) {
					result := domain.ModelResult{Usage: domain.ModelUsage{Input: 70, Output: 30}}
					if strings.HasPrefix(req.Instructions, "Summarize the conversation") {
						result.Message.Text = "short summary"
					} else {
						result.Message.ToolCalls = []domain.ModelToolCall{{ID: "call", Name: "write", Arguments: json.RawMessage(`{}`)}}
					}
					return result, nil
				},
			}
			repo := &nativeMemory{}
			tools := &nativeTestTools{}
			goal := &domain.Goal{Objective: "ship", Status: domain.GoalPaused, TokenBudget: 100}
			cfg := NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test", Goal: goal}, Model: model, Tools: tools, Repo: repo}
			if compact {
				cfg.ContextWindow = 1000
				cfg.Conversation.Messages = []domain.ModelMessage{
					{Role: "user", Text: strings.Repeat("history ", 400)},
					{Role: "assistant", Text: "previous reply"},
				}
			}
			r := NewNativeRuntime(cfg)
			t.Cleanup(func() { _ = r.Close() })
			if err := r.Send(context.Background(), "turn", "/goal resume"); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			g := savedGoal(t, repo)
			if g.Status != domain.GoalBudgetLimited || g.TokensUsed != 100 || len(model.agent) != 1 || len(model.audits) != 0 || tools.calls != 0 {
				t.Fatalf("goal %+v, requests %d, audits %d, tools %d", g, len(model.agent), len(model.audits), tools.calls)
			}
			if events[len(events)-1].Result.IsError || !strings.Contains(notices(events), "Goal budgetLimited") {
				t.Fatal("budget stop should be announced as a normal outcome")
			}
		})
	}
}

func TestGoalAuditSeesTheEndOfALongReplyAsValidText(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) { return `{"verdict":"complete","note":"ok"}`, nil }}
	model.reply = func(int, domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "начало" + strings.Repeat("ж", goalReplyLimit) + " итог: готово"}}, nil
	}
	goalRun(t, model, "/goal ship")
	seen := model.audits[0].Messages[0].Text
	if !utf8.ValidString(seen) || strings.Contains(seen, "начало") || !strings.Contains(seen, "итог: готово") {
		t.Fatalf("audit input cut badly: valid=%v", utf8.ValidString(seen))
	}
}

func TestGoalDoesNotRunBlindWhenTheAuditorKeepsFailing(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) { return "I think it is fine", nil }}
	_, repo, _ := goalRun(t, model, "/goal ship")
	if g := savedGoal(t, repo); g.Status != domain.GoalPaused || len(model.agent) != domain.GoalAuditFailLimit || !strings.Contains(g.Note, "audit") {
		t.Fatalf("%+v after %d steps", g, len(model.agent))
	}
	model = &goalModel{verdict: func(int) (string, error) { return `{"verdict":"maybe"}`, nil }}
	_, repo, _ = goalRun(t, model, "/goal ship")
	if g := savedGoal(t, repo); g.Status != domain.GoalPaused {
		t.Fatalf("unknown verdict accepted: %+v", g)
	}
}

func TestGoalCommandsManageTheGoalWithoutCallingTheModel(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) { return `{"verdict":"complete","note":"ok"}`, nil }}
	r, repo, events := goalRun(t, model, "/goal", "/goal pause", "/goal resume", "/goal budget 10")
	if len(model.agent) != 0 || savedGoal(t, repo) != nil {
		t.Fatalf("commands without a goal reached the model %d times", len(model.agent))
	}
	if shown := notices(events); strings.Count(shown, "No goal is set") != 4 || !strings.Contains(shown, GoalUsage) {
		t.Fatalf("notices: %s", shown)
	}
	send := func(text string) string {
		t.Helper()
		if err := r.Send(context.Background(), "turn", text); err != nil {
			t.Fatal(err)
		}
		return notices(nativeEnd(t, r))
	}
	send("/goal budget cuts analysis")
	if g := savedGoal(t, repo); g == nil || g.Objective != "budget cuts analysis" || g.Status != domain.GoalComplete {
		t.Fatalf("objective starting with a command word: %+v", g)
	}
	steps := len(model.agent)
	if shown := send("/goal"); !strings.Contains(shown, "budget cuts analysis") {
		t.Fatalf("summary: %s", shown)
	}
	send("/goal budget 9000")
	send("/goal pause")
	if g := savedGoal(t, repo); g.TokenBudget != 9000 || g.Status != domain.GoalComplete || len(model.agent) != steps {
		t.Fatalf("%+v after %d steps", g, len(model.agent))
	}
	send("/goal resume")
	if g := savedGoal(t, repo); g.Status != domain.GoalComplete || len(model.agent) != steps+1 {
		t.Fatalf("resume did not run: %+v", g)
	}
	if err := r.Send(context.Background(), "turn", "/goal clear"); err != nil {
		t.Fatal(err)
	}
	if seen, ok := reportedGoal(nativeEnd(t, r)); !ok || seen != nil {
		t.Fatalf("session not told the goal was cleared: %+v %v", seen, ok)
	}
	send("/goalkeeper stats")
	saved, _ := repo.LoadConversation(context.Background(), "native")
	if saved.Goal != nil || saved.Messages[len(saved.Messages)-2].Text != "/goalkeeper stats" {
		t.Fatalf("goal %+v messages %+v", saved.Goal, saved.Messages)
	}
	send("/goal " + strings.Repeat("x", domain.GoalObjectiveLimit+1))
	if savedGoal(t, repo) != nil {
		t.Fatal("oversized objective accepted")
	}
}

func TestGoalCommandSentDuringTheRunIsAppliedNotShownToTheModel(t *testing.T) {
	repo := &nativeMemory{}
	tools := &nativeTestTools{}
	model := &goalModel{verdict: func(int) (string, error) { return `{"verdict":"continue","note":""}`, nil }}
	model.reply = func(n int, _ domain.ModelRequest) (domain.ModelResult, error) {
		if n == 1 {
			return domain.ModelResult{Message: domain.ModelMessage{ToolCalls: []domain.ModelToolCall{{ID: "c", Name: "write", Arguments: json.RawMessage(`{}`)}}}}, nil
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "step done"}}, nil
	}
	r := nativeTestRuntime(t, model, tools, repo)
	tools.exec = func(context.Context, domain.ModelToolCall) (string, error) {
		return "written", r.Steer(context.Background(), "/goal pause")
	}
	if err := r.Send(context.Background(), "turn", "/goal ship"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	saved, _ := repo.LoadConversation(context.Background(), "native")
	if saved.Goal.Status != domain.GoalPaused || saved.Goal.Note != "paused by the user" || len(model.audits) != 0 || len(model.agent) != 2 {
		t.Fatalf("goal %+v audits %d steps %d", saved.Goal, len(model.audits), len(model.agent))
	}
	for _, m := range saved.Messages {
		if strings.Contains(m.Text, "/goal pause") {
			t.Fatalf("command reached the model: %+v", m)
		}
	}
	if !strings.Contains(notices(events), "Goal paused") {
		t.Fatal("pause not shown")
	}
}

func TestSubagentTreatsGoalTextAsItsTask(t *testing.T) {
	repo := &nativeMemory{}
	model := &goalModel{verdict: func(int) (string, error) { return "", errors.New("audited a subagent") }}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test", Parent: "root", Depth: 1}, Model: model, Tools: &nativeTestTools{}, Repo: repo})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "turn", "/goal ship"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	saved, _ := repo.LoadConversation(context.Background(), "native")
	if saved.Goal != nil || saved.Messages[0].Text != "/goal ship" || len(model.audits) != 0 {
		t.Fatalf("%+v", saved)
	}
}

func TestImageOnlyMessageStillReachesTheModel(t *testing.T) {
	model := &goalModel{}
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"}, Model: model, Tools: &nativeTestTools{}, Repo: repo, LoadImages: func(context.Context, []app.Image) ([]domain.ModelImage, error) {
		return []domain.ModelImage{{URL: "data:image/png;base64,AA=="}}, nil
	}})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.SendImages(context.Background(), "turn", "", []app.Image{{}}); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	if len(model.agent) != 1 || len(model.agent[0].Messages) != 1 || len(model.agent[0].Messages[0].Images) != 1 {
		t.Fatalf("image-only input dropped: %+v", model.agent)
	}
}

func TestGoalAuditUsesTheConfiguredAuditorModel(t *testing.T) {
	model := &goalModel{verdict: func(int) (string, error) { return `{"verdict":"complete","note":"ok"}`, nil }}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "codex:big", Effort: "high"}, Model: model, Tools: &nativeTestTools{}, Repo: &nativeMemory{}, GoalAuditor: "openrouter:small"})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "turn", "/goal ship"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	if audit := model.audits[0]; audit.Model != "openrouter:small" || audit.Effort != "" {
		t.Fatalf("audit ran on %q effort %q", audit.Model, audit.Effort)
	}
	if step := model.agent[0]; step.Model != "codex:big" || step.Effort != "high" {
		t.Fatalf("agent step ran on %q effort %q", step.Model, step.Effort)
	}
}
