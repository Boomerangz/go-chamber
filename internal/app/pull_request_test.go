package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestParsePullRequestURLAcceptsOnlySupportedCanonicalReferences(t *testing.T) {
	for _, tc := range []struct {
		url, repo string
		number    int64
	}{
		{"https://github.com/Owner/repo/pull/32/files#diff-abc", "owner/repo", 32},
		{"https://gitlab.com/group/subgroup/repo/-/merge_requests/17?view=parallel", "group/subgroup/repo", 17},
		{"http://github.com/owner/repo/pull/1", "", 0},
		{"https://github.com.evil.test/owner/repo/pull/1", "", 0},
		{"https://github.com:8443/owner/repo/pull/1", "", 0},
		{"https://user:pass@github.com/owner/repo/pull/1", "", 0},
		{"https://github.com/owner/%2Fother/pull/1", "", 0},
		{"https://gitlab.com/group/../repo/-/merge_requests/1", "", 0},
		{"https://github.com/owner/repo/pull/0", "", 0},
	} {
		ref, err := ParsePullRequestURL(tc.url)
		if tc.number == 0 {
			if !errors.Is(err, ErrInvalidPullRequest) {
				t.Fatalf("%q returned %+v, %v", tc.url, ref, err)
			}
		} else if err != nil || ref.Repository != tc.repo || ref.Number != tc.number {
			t.Fatalf("%q returned %+v, %v", tc.url, ref, err)
		}
	}
}

type pullRequestGitStub struct {
	remoteURLs []string
}

func (g *pullRequestGitStub) Toplevel(context.Context, string) (string, error) { return "/repo", nil }
func (g *pullRequestGitStub) RemoteURLs(context.Context, string) ([]string, error) {
	return g.remoteURLs, nil
}
func (g *pullRequestGitStub) ParsePullRequestPatch(context.Context, string, string) ([]PullRequestFile, error) {
	return []PullRequestFile{{Path: "src.go", Diff: "+hosted contents"}}, nil
}

type pullRequestReaderFunc func(context.Context, string, PullRequestRef) (PullRequestMetadata, string, error)

func (f pullRequestReaderFunc) ReadPullRequest(ctx context.Context, root string, ref PullRequestRef) (PullRequestMetadata, string, error) {
	return f(ctx, root, ref)
}

func TestPullRequestReferencePreviewIsReadOnlyAndIndependentOfProjectRemotes(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := newArchiveManager(t)
	native, err := m.CreateSession(ctx, domain.AgentNative, "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	codex, err := m.CreateSession(ctx, domain.AgentCodex, "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	head := strings.Repeat("a", 40)
	hosts := pullRequestReaderFunc(func(_ context.Context, dir string, ref PullRequestRef) (PullRequestMetadata, string, error) {
		reads++
		if dir != native.Cwd || ref.Host != "github.com" || ref.Repository != "acme/linked" || ref.Number != 17 {
			t.Fatalf("unexpected read %q %+v", dir, ref)
		}
		return PullRequestMetadata{Base: strings.Repeat("b", 40), Head: head, ChangedFiles: 1}, "patch", nil
	})
	pulls := NewPullRequests(m, &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/current.git"}}, hosts)
	const link = "https://github.com/acme/linked/pull/17/files"
	preview, err := pulls.ReferencePreview(ctx, native.ID, link)
	if err != nil || preview.URL != "https://github.com/acme/linked/pull/17" || preview.Snapshot == "" || preview.Head != head || len(preview.Files) != 1 {
		t.Fatalf("preview %+v, %v", preview, err)
	}
	if _, err := pulls.ReferencePreview(ctx, codex.ID, link); !errors.Is(err, ErrInvalidPullRequest) {
		t.Fatalf("external agent: %v", err)
	}
	if _, err := pulls.Preview(ctx, native.ID, link); !errors.Is(err, ErrInvalidPullRequest) {
		t.Fatalf("review scope: %v", err)
	}
	if reads != 1 {
		t.Fatalf("host read %d times", reads)
	}
}

func TestPullRequestReviewChecksProjectAndPinnedSnapshotBeforeStarting(t *testing.T) {
	ctx := context.Background()
	m, _, _, factory := newArchiveManager(t)
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo/subdir")
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/service/pull/17"
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/other.git"}}
	head := strings.Repeat("a", 40)
	reads := 0
	reader := pullRequestReaderFunc(func(_ context.Context, root string, ref PullRequestRef) (PullRequestMetadata, string, error) {
		reads++
		if root != "/repo" || ref.Repository != "acme/service" {
			t.Fatalf("root %q, ref %+v", root, ref)
		}
		return PullRequestMetadata{Title: "Service", Base: strings.Repeat("b", 40), Head: head, ChangedFiles: 1}, "patch", nil
	})
	pulls := NewPullRequests(m, git, reader)
	if _, err := pulls.Preview(ctx, session.ID, url); !errors.Is(err, ErrInvalidPullRequest) || reads != 0 {
		t.Fatalf("unrelated remote read: %v, reads %d", err, reads)
	}
	git.remoteURLs = []string{"git@github.com:ACME/Service.git"}
	preview, err := pulls.Preview(ctx, session.ID, url)
	if err != nil || preview.Head != head || preview.Snapshot == "" || len(preview.Files) != 1 {
		t.Fatalf("preview %+v, %v", preview, err)
	}
	links := &testReviewLinks{}
	reviews := NewNativeReviews(ctx, m, nil, walkthroughCatalog{{ID: "router:reviewer"}}, links).WithPullRequests(pulls)
	input := NativeReviewInput{Model: "router:reviewer", PullRequest: &PullRequestSelection{URL: url, Snapshot: preview.Snapshot}}
	head = strings.Repeat("c", 40)
	if _, err := reviews.Start(ctx, session.ID, input); !errors.Is(err, ErrPullRequestChanged) || len(factory.requests()) != 0 {
		t.Fatalf("changed preview launched a session: %v", err)
	}
	preview, err = pulls.Preview(ctx, session.ID, url)
	if err != nil {
		t.Fatal(err)
	}
	input.PullRequest.Snapshot = preview.Snapshot
	runtime := newFakeRuntime("remote-review")
	factory.next = runtime
	result, err := reviews.Start(ctx, session.ID, input)
	if err != nil || result.StartError != "" || result.Session.Cwd != "/repo" || result.Session.PermissionMode != "read-only" || result.Session.Title != "Review · acme/service #17" ||
		len(links.links) != 1 || links.links[0].PullRequest == nil || links.links[0].PullRequest.Head != head {
		t.Fatalf("launched review %+v, links %+v, error %v", result, links.links, err)
	}
	sent := runtime.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].text, `"scope":"pull-request"`) || !strings.Contains(sent[0].text, `"head":"`+head+`"`) ||
		!strings.Contains(sent[0].text, "+hosted contents") {
		t.Fatalf("model requests %+v", sent)
	}
}
