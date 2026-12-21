package nativecore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeCompactionPreservesRecentToolGroupsAndRollsBackFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			repo := &nativeMemory{}
			history := []domain.ModelMessage{{Role: "user", Text: strings.Repeat("old context ", 1000)}, {Role: "assistant", Text: "old answer"}, {Role: "user", Text: "recent task"}, {Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "a", Name: "read", Arguments: []byte(`{}`)}}}, {Role: "tool", CallID: "a", Text: "recent result"}, {Role: "assistant", Text: "recent answer"}}
			model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
				if len(req.Tools) != 0 {
					t.Error("summary can execute tools")
				}
				if fail {
					return domain.ModelResult{}, errors.New("offline")
				}
				return domain.ModelResult{Message: domain.ModelMessage{Text: "Decisions and unfinished work."}}, nil
			})
			r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "n", Messages: history}, Tools: &nativeTestTools{}, Repo: repo, Model: model})
			defer func() { _ = r.Close() }()
			if err := r.Send(context.Background(), "t", "/compact"); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			saved, _ := repo.LoadConversation(context.Background(), "n")
			if fail {
				if len(saved.Messages) != len(history) || saved.Messages[0].Text != history[0].Text || !events[len(events)-1].Result.IsError {
					t.Fatal("failed compaction changed history")
				}
				return
			}
			if len(saved.Messages) != 5 || !strings.Contains(saved.Messages[0].Text, "Decisions") || saved.Messages[2].ToolCalls[0].ID != "a" || saved.Messages[3].CallID != "a" {
				t.Fatalf("%+v", saved.Messages)
			}
		})
	}
}

func TestNativeCompactsWithinLongSingleTaskWithoutOrphanToolResults(t *testing.T) {
	history := []domain.ModelMessage{{Role: "user", Text: "large task"}}
	for i := 0; i < 8; i++ {
		id := fmt.Sprint(i)
		history = append(history, domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: id, Name: "read", Arguments: []byte(`{}`)}}}, domain.ModelMessage{Role: "tool", CallID: id, Text: strings.Repeat("data", 1000)})
	}
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "task and findings"}}, nil
	})
	r := NewNativeRuntime(NativeRuntimeConfig{Conversation: domain.Conversation{ID: "n", Messages: history}, Model: model, Repo: &nativeMemory{}, Tools: &nativeTestTools{}})
	defer func() { _ = r.Close() }()
	if err := r.compact(context.Background(), manualCut(history), ""); err != nil {
		t.Fatal(err)
	}
	got := r.cfg.Conversation.Messages
	if len(got) >= len(history) || got[0].Role != "user" || got[1].Role != "assistant" {
		t.Fatal("single long task was not compacted at a tool-group boundary")
	}
	for i := 1; i < len(got); i += 2 {
		if len(got[i].ToolCalls) != 1 || got[i+1].CallID != got[i].ToolCalls[0].ID {
			t.Fatal("orphaned tool result")
		}
	}
}

// compactionScript drives a turn: the model reads `reads` files, one per step,
// then answers. Each step says `say` bytes, which no clearing of tool outputs
// can take back. Summary requests go to summarize.
type compactionScript struct {
	reads     int
	say       int
	steps     int
	summaries int
	last      domain.ModelRequest
	summarize func(domain.ModelRequest) (domain.ModelResult, error)
}

func (s *compactionScript) Stream(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	if strings.HasPrefix(req.Instructions, "Summarize") {
		s.summaries++
		return s.summarize(req)
	}
	s.last = req
	s.steps++
	if s.steps <= s.reads {
		id := fmt.Sprint(s.steps)
		return domain.ModelResult{Message: domain.ModelMessage{Text: strings.Repeat("y", s.say), ToolCalls: []domain.ModelToolCall{{ID: id, Name: "write", Arguments: fmt.Appendf(nil, `{"step":%d}`, s.steps)}}}}, nil
	}
	return domain.ModelResult{Message: domain.ModelMessage{Text: "done"}}, nil
}

func runCompactionTurn(t *testing.T, script *compactionScript, window, resultBytes int, history []domain.ModelMessage) (domain.TurnResult, []domain.Event) {
	t.Helper()
	tools := &nativeTestTools{exec: func(context.Context, domain.ModelToolCall) (string, error) {
		return strings.Repeat("x", resultBytes), nil
	}}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", ContextWindow: window, Conversation: domain.Conversation{ID: "n", Messages: history}, Model: script, Tools: tools, Repo: &nativeMemory{}})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "Find why the build fails and fix it."); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	return *events[len(events)-1].Result, events
}

func TestNativeFirstTurnReadingLargeFilesIsNotCompacted(t *testing.T) {
	script := &compactionScript{reads: 4, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "The user wants the failing build fixed."}}, nil
	}}
	result, _ := runCompactionTurn(t, script, 128000, 30000, nil)
	if result.IsError || script.summaries != 0 {
		t.Fatalf("120 KB of reads in a 128k-token window: error=%q summaries=%d", result.Error, script.summaries)
	}
}

func TestNativeAutoCompactionSummarizesOlderStepsAndKeepsTheRecentOnes(t *testing.T) {
	var summarized []domain.ModelMessage
	script := &compactionScript{reads: 3, say: 9000, summarize: func(req domain.ModelRequest) (domain.ModelResult, error) {
		summarized = req.Messages[:len(req.Messages)-1]
		return domain.ModelResult{Message: domain.ModelMessage{Text: "Read two files; the build fails in step two."}}, nil
	}}
	// About 2,250 tokens a step in a 10,000-token window: the third step
	// crosses the threshold before the fourth request.
	result, _ := runCompactionTurn(t, script, 10000, 0, nil)
	if result.IsError || script.summaries != 1 {
		t.Fatalf("error=%q summaries=%d", result.Error, script.summaries)
	}
	if len(summarized) != 5 || summarized[0].Role != "user" || summarized[4].CallID != "2" {
		t.Fatalf("summarized the wrong span: %+v", summarized)
	}
	got := script.last.Messages
	if len(got) != 3 || !strings.HasPrefix(got[0].Text, "Summary of earlier conversation") || got[1].ToolCalls[0].ID != "3" || got[2].CallID != "3" {
		t.Fatalf("the newest step must stay whole after the summary: %+v", got)
	}
}

func TestNativeFailedAutoCompactionContinuesTheTurn(t *testing.T) {
	script := &compactionScript{reads: 4, say: 9000, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{}, errors.New("offline")
	}}
	result, events := runCompactionTurn(t, script, 10000, 0, nil)
	if result.IsError || result.Text != "done" {
		t.Fatalf("a failed compaction ended the turn: %q", result.Error)
	}
	// One attempt at the threshold; the next step has not grown enough to try again.
	if script.summaries != 1 || len(script.last.Messages) != 9 {
		t.Fatalf("summaries=%d messages=%d", script.summaries, len(script.last.Messages))
	}
	noticed := false
	for _, ev := range events {
		if ev.Item != nil && strings.Contains(ev.Item.Text, "not compacted") {
			noticed = true
		}
	}
	if !noticed {
		t.Fatal("the transcript does not say the context was kept whole")
	}
}

func TestNativeCompactionThatDoesNotShrinkKeepsHistory(t *testing.T) {
	script := &compactionScript{reads: 3, say: 9000, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: strings.Repeat("verbose ", 10000)}}, nil
	}}
	result, _ := runCompactionTurn(t, script, 10000, 0, nil)
	if result.IsError || script.summaries != 1 || len(script.last.Messages) != 7 {
		t.Fatalf("error=%q summaries=%d messages=%d", result.Error, script.summaries, len(script.last.Messages))
	}
}

func TestNativeImagesCountAsImagesNotAsTheirBytes(t *testing.T) {
	screenshot := domain.ModelImage{URL: "data:image/png;base64," + strings.Repeat("A", 400000)}
	history := []domain.ModelMessage{{Role: "user", Text: "what is on the screen?", Images: []domain.ModelImage{screenshot}}, {Role: "assistant", Text: "A login form."}}
	script := &compactionScript{summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "summary"}}, nil
	}}
	result, _ := runCompactionTurn(t, script, 128000, 0, history)
	if result.IsError || script.summaries != 0 {
		t.Fatalf("a screenshot set off compaction: error=%q summaries=%d", result.Error, script.summaries)
	}
}

func TestNativeCompactionHeedsTheContextTheProviderReported(t *testing.T) {
	history := []domain.ModelMessage{{Role: "user", Text: strings.Repeat("old context ", 4000)}, {Role: "assistant", Text: "ok"}}
	script := &compactionScript{reads: 1, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "Earlier: old context."}}, nil
	}}
	reported := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
		res, err := script.Stream(ctx, req, emit)
		// Instructions and tool schemas the history does not show.
		res.Usage.Input = 70000
		return res, err
	})
	tools := &nativeTestTools{}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", ContextWindow: 100000, Conversation: domain.Conversation{ID: "n", Messages: history}, Model: reported, Tools: tools, Repo: &nativeMemory{}})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "task"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if events[len(events)-1].Result.IsError || script.summaries != 1 {
		t.Fatalf("70k reported tokens in a 100k window: summaries=%d", script.summaries)
	}
}

func TestNativeCompactCommandSaysWhenThereIsNothingToCompact(t *testing.T) {
	model := nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
		t.Error("nothing to summarize, yet the model was asked")
		return domain.ModelResult{}, nil
	})
	r := NewNativeRuntime(NativeRuntimeConfig{Conversation: domain.Conversation{ID: "n", Messages: []domain.ModelMessage{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "hello"}}}, Model: model, Repo: &nativeMemory{}, Tools: &nativeTestTools{}})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "/compact"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if res := events[len(events)-1].Result; res.IsError || res.Text != "Nothing to compact yet." {
		t.Fatalf("%+v", res)
	}
}

func TestNativeReplayCountsInPlaceOfText(t *testing.T) {
	replay := domain.ModelReplay{Format: "responses-v1", Data: []byte(`[` + strings.Repeat(`"x",`, 1000) + `"x"]`)}
	plain := estimateTokens([]domain.ModelMessage{{Role: "assistant", Text: strings.Repeat("y", 400)}})
	replayed := estimateTokens([]domain.ModelMessage{{Role: "assistant", Text: strings.Repeat("y", 400), Replay: replay}})
	if plain != 104 || replayed != 4+len(replay.Data)/4 {
		t.Fatalf("plain=%d replayed=%d", plain, replayed)
	}
}

func TestNativeAutoCutLeavesASmallPrefixAlone(t *testing.T) {
	history := []domain.ModelMessage{{Role: "user", Text: "short task"}, {Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "a", Name: "read", Arguments: []byte(`{}`)}}}, {Role: "tool", CallID: "a", Text: strings.Repeat("x", 80000)}}
	if cut := autoCut(history, 2500, 1000); cut != 0 {
		t.Fatalf("summarizing a ten-token prompt cannot help, cut=%d", cut)
	}
}

func TestNativeStopDuringAutoCompactionStopsTheTurn(t *testing.T) {
	var r *NativeRuntime
	script := &compactionScript{reads: 3, say: 9000, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		_ = r.Interrupt(context.Background())
		return domain.ModelResult{}, context.Canceled
	}}
	tools := &nativeTestTools{exec: func(context.Context, domain.ModelToolCall) (string, error) {
		return "ok", nil
	}}
	r = NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", ContextWindow: 10000, Conversation: domain.Conversation{ID: "n"}, Model: script, Tools: tools, Repo: &nativeMemory{}})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "task"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if res := events[len(events)-1].Result; !res.Stopped || script.steps != 3 {
		t.Fatalf("stopped=%v steps=%d", res.Stopped, script.steps)
	}
}
