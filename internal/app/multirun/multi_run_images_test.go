package multirun

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type comparisonImagesFunc func(context.Context, domain.SessionID, domain.SessionID, []string) ([]app.Image, error)

func (f comparisonImagesFunc) CopyImages(ctx context.Context, from, to domain.SessionID, ids []string) ([]app.Image, error) {
	return f(ctx, from, to, ids)
}

type comparisonImageSessions struct {
	*app.Manager
	sent chan []app.Image
}

func (s comparisonImageSessions) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	no := false
	return []app.ModelInfo{{ID: "test:vision"}, {ID: "test:text", Images: &no}}, nil
}

func (s comparisonImageSessions) SendInput(_ context.Context, _ domain.SessionID, _ string, images []app.Image) error {
	s.sent <- images
	return nil
}

func TestMultiRunCopiesFirstPromptImagesAndSkipsTextOnlyModels(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	original := &domain.Item{ID: "first", Kind: domain.ItemUserMessage, Images: []string{"first.png", "second.jpg"}}
	history := sourceRunHistory{0: {Events: []domain.Event{
		{Seq: 1, Type: domain.EventItemUpdated, Item: original},
		{Seq: 2, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply"}},
	}}}
	sessions := comparisonImageSessions{Manager: manager, sent: make(chan []app.Image, 1)}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	copier := comparisonImagesFunc(func(_ context.Context, from, to domain.SessionID, ids []string) ([]app.Image, error) {
		if from != source.ID || to == from || !slices.Equal(ids, original.Images) {
			return nil, errors.New("copier received invalid arguments")
		}
		return []app.Image{{ID: ids[0]}, {ID: ids[1]}}, nil
	})
	runs := NewMultiRuns(ctx, repo, sessions, nil, nil, history, copier)
	resolved, err := runs.ComparisonSource(ctx, source.ID)
	if err != nil || resolved.ImageCount != 2 {
		t.Fatalf("comparison source = %+v, %v", resolved, err)
	}
	group, err := runs.AskAnotherModel(ctx, source.ID, MultiRunSourceInput{
		Choices: []MultiRunChoice{{Model: "test:text"}, {Model: "test:vision"}},
	})
	if err != nil || group.ImageSource != source.ID || !slices.Equal(group.PromptImages, original.Images) {
		t.Fatalf("group %+v, %v", group, err)
	}
	eventually(t, "image run succeeded and text-only model was rejected", func() bool {
		group, err = repo.GetMultiRun(ctx, group.ID)
		return err == nil && group.Runs[1].Status == "failed" && group.Runs[2].Status == "launched"
	})
	if group.Runs[1].SessionID != "" || group.Runs[2].SessionID == "" {
		t.Fatalf("runs %+v", group.Runs)
	}
	got := <-sessions.sent
	if !slices.Equal(got, []app.Image{{ID: original.Images[0]}, {ID: original.Images[1]}}) {
		t.Fatalf("sent images %+v", got)
	}
}

func TestMultiRunCanCopyFromAnExistingLaneOrReturnTheCopyFailure(t *testing.T) {
	ctx := context.Background()
	sessions := comparisonImageSessions{sent: make(chan []app.Image, 1)}
	group := MultiRun{ImageSource: "original", PromptImages: []string{"prompt.png"}, Runs: []MultiRunEntry{
		{SessionID: "original", Status: "launched"},
		{SessionID: "not-started", Status: "queued"},
		{SessionID: "previous", Status: "launched"},
	}}
	var calls []domain.SessionID
	missing := errors.New("no image on disk")
	copier := comparisonImagesFunc(func(_ context.Context, from, to domain.SessionID, ids []string) ([]app.Image, error) {
		calls = append(calls, from)
		if from == "previous" && to == "new" {
			return []app.Image{{ID: ids[0]}}, nil
		}
		return nil, missing
	})
	runs := NewMultiRuns(ctx, nil, sessions, nil, nil, nil, copier)
	if err := runs.sendMultiRunPrompt(group, "new", ""); err != nil {
		t.Fatal(err)
	}
	if got := <-sessions.sent; !slices.Equal(got, []app.Image{{ID: "prompt.png"}}) ||
		!slices.Equal(calls, []domain.SessionID{"original", "previous"}) {
		t.Fatalf("backup copies tried %v, sent images %+v", calls, got)
	}
	if err := runs.sendMultiRunPrompt(group, "another", ""); !errors.Is(err, missing) || len(sessions.sent) != 0 {
		t.Fatalf("unavailable images returned %v and left %d messages", err, len(sessions.sent))
	}
	runs = NewMultiRuns(ctx, nil, sessions, nil, nil, nil, nil)
	if err := runs.sendMultiRunPrompt(group, "another", ""); err == nil || len(sessions.sent) != 0 {
		t.Fatalf("unavailable image storage returned %v and left %d messages", err, len(sessions.sent))
	}
}
