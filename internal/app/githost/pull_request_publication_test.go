package githost

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type publicationMemory map[string]PullRequestPublicationRecord

func (m publicationMemory) Load(_ context.Context, _ domain.SessionID, key string) (*PullRequestPublicationRecord, error) {
	if found, ok := m[key]; ok {
		return &found, nil
	}
	return nil, nil
}

func (m publicationMemory) Reserve(ctx context.Context, id domain.SessionID, key, fingerprint string) (bool, error) {
	existing, _ := m.Load(ctx, id, key)
	if existing != nil {
		return false, nil
	}
	m[key] = PullRequestPublicationRecord{Fingerprint: fingerprint, Receipt: PullRequestPublicationReceipt{Status: "pending"}}
	return true, nil
}

func (m publicationMemory) Finish(_ context.Context, _ domain.SessionID, key string, receipt PullRequestPublicationReceipt) error {
	entry := m[key]
	entry.Receipt = receipt
	m[key] = entry
	return nil
}

type publicationWriter func(context.Context, string, app.PullRequestSubject, PullRequestPublicationAction, string) PullRequestPublicationReceipt

func (f publicationWriter) PublishPullRequest(ctx context.Context, dir string, subject app.PullRequestSubject, action PullRequestPublicationAction, body string) PullRequestPublicationReceipt {
	return f(ctx, dir, subject, action, body)
}

func (publicationWriter) ReplyPullRequest(context.Context, string, app.PullRequestRef, PullRequestReplyInput) PullRequestPublicationReceipt {
	panic("unexpected thread reply")
}

type testThreadWriter struct {
	publicationWriter
	reply func(app.PullRequestRef, PullRequestReplyInput) PullRequestPublicationReceipt
}

func (w testThreadWriter) ReplyPullRequest(_ context.Context, _ string, ref app.PullRequestRef, input PullRequestReplyInput) PullRequestPublicationReceipt {
	return w.reply(ref, input)
}

func TestThreadReplyRecoversRecordedResultWithoutAnotherHostWrite(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/service/pull/17"
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}
	pulls := NewPullRequests(m, git, nil)
	writes := 0
	writer := testThreadWriter{reply: func(ref app.PullRequestRef, input PullRequestReplyInput) PullRequestPublicationReceipt {
		writes++
		if ref.URL != url || input.Comment != "inline-11" || input.Body != "Thanks for the review." {
			t.Fatalf("reply to %+v: %+v", ref, input)
		}
		return PullRequestPublicationReceipt{Status: "published", Activity: &PullRequestActivityItem{ID: "inline-19", Parent: "inline-11"}}
	}}
	service := NewPullRequestPublications(pulls, &testReviewLinks{}, writer, publicationMemory{})
	input := PullRequestReplyInput{Key: strings.Repeat("1", 32), URL: url, Comment: "inline-11", Body: "Thanks for the review."}
	if got, err := service.Reply(ctx, session.ID, input); err != nil || got.Activity == nil || got.Activity.ID != "inline-19" || writes != 1 {
		t.Fatalf("reply %+v, %v, %d writes", got, err, writes)
	}
	git.remoteURLs = nil
	if got, err := service.Status(ctx, session.ID, input.Key); err != nil || got.Activity == nil || got.Activity.Parent != "inline-11" {
		t.Fatalf("receipt %+v, %v", got, err)
	}
	if got, err := service.Reply(ctx, session.ID, input); err != nil || got.Status != "published" || writes != 1 {
		t.Fatalf("duplicate reply %+v, %v, %d writes", got, err, writes)
	}
	input.Comment = "inline-12"
	if _, err := service.Reply(ctx, session.ID, input); !errors.Is(err, ErrPullRequestPublicationConflict) || writes != 1 {
		t.Fatalf("reused reply key: %v, %d writes", err, writes)
	}
}

func TestPullRequestPublicationRequiresPinnedSelectionAndDeduplicatesTheWrite(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	source, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	review, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/service/pull/17"
	head := strings.Repeat("a", 40)
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}
	pulls := NewPullRequests(m, git, pullRequestReaderFunc(func(context.Context, string, app.PullRequestRef) (app.PullRequestMetadata, string, error) {
		return app.PullRequestMetadata{Base: strings.Repeat("0", 40), Head: head, State: "open", ChangedFiles: 1}, "patch", nil
	}))
	preview, err := pulls.Preview(ctx, source.ID, url)
	if err != nil {
		t.Fatal(err)
	}
	links := &testReviewLinks{links: []app.NativeReviewLink{{SourceID: source.ID, ReviewID: review.ID, PullRequest: &preview.PullRequestSubject, PullRequestSnapshot: preview.Snapshot}}}
	writes := 0
	writer := publicationWriter(func(_ context.Context, dir string, subject app.PullRequestSubject, action PullRequestPublicationAction, body string) PullRequestPublicationReceipt {
		writes++
		if dir != "/repo" || subject.Head != head || subject.URL != url || action != PullRequestRequestChanges || body != "Please add a test." {
			t.Fatalf("unexpected publication %s, %+v, %s, %q", dir, subject, action, body)
		}
		return PullRequestPublicationReceipt{Status: "published", URL: url + "#pullrequestreview-5"}
	})
	service := NewPullRequestPublications(pulls, links, writer, publicationMemory{})
	input := PullRequestPublicationInput{Key: strings.Repeat("1", 32), Action: PullRequestRequestChanges, Body: " Please add a test. "}
	if _, err := service.Publish(ctx, source.ID, input); !errors.Is(err, app.ErrInvalidPullRequest) || writes != 0 {
		t.Fatalf("source could use another session's pinned review: %v, %d writes", err, writes)
	}
	if got, err := service.Publish(ctx, review.ID, input); err != nil || got.Status != "published" || writes != 1 {
		t.Fatalf("publication %+v, %v, %d writes", got, err, writes)
	}
	head = strings.Repeat("b", 40)
	if got, err := service.Publish(ctx, review.ID, input); err != nil || got.Status != "published" || writes != 1 {
		t.Fatalf("duplicate publication %+v, %v, %d writes", got, err, writes)
	}
	conflicting := input
	conflicting.Body = "Different findings."
	if _, err := service.Publish(ctx, review.ID, conflicting); !errors.Is(err, ErrPullRequestPublicationConflict) || writes != 1 {
		t.Fatalf("reused publication key: %v, %d writes", err, writes)
	}
	input.Key = strings.Repeat("2", 32)
	if _, err := service.Publish(ctx, review.ID, input); !errors.Is(err, app.ErrPullRequestChanged) || writes != 1 {
		t.Fatalf("old review revision published: %v, %d writes", err, writes)
	}
	input.PullRequest = &app.PullRequestSelection{URL: url, Snapshot: preview.Snapshot}
	if _, err := service.Publish(ctx, source.ID, input); !errors.Is(err, app.ErrPullRequestChanged) || writes != 1 {
		t.Fatalf("old preview revision published: %v, %d writes", err, writes)
	}
}
