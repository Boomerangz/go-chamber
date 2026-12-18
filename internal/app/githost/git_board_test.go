package githost

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type boardHostStub struct {
	query        func(string, GitBoardQuery) (GitBoardPage, error)
	detail       func() (GitBoardDetail, error)
	update       func(string, HostedRepository, GitBoardKind, int64, GitBoardUpdate) (GitBoardItem, error)
	updateBranch func(string, HostedRepository, int64, GitBoardBranchUpdate) error
}

func (s boardHostStub) ListGitBoardItems(_ context.Context, root string, q GitBoardQuery) (GitBoardPage, error) {
	return s.query(root, q)
}

func (s boardHostStub) ReadGitBoardItem(context.Context, string, HostedRepository, GitBoardKind, int64) (GitBoardDetail, error) {
	if s.detail != nil {
		return s.detail()
	}
	return GitBoardDetail{}, errors.New("unexpected detail")
}

func (s boardHostStub) UpdateGitBoardItem(_ context.Context, root string, repo HostedRepository, kind GitBoardKind, number int64, change GitBoardUpdate) (GitBoardItem, error) {
	if s.update != nil {
		return s.update(root, repo, kind, number, change)
	}
	return GitBoardItem{}, ErrInvalidGitBoard
}

func (s boardHostStub) ListGitBoardLabels(context.Context, string, HostedRepository) ([]GitBoardLabel, error) {
	return nil, ErrInvalidGitBoard
}

func (s boardHostStub) ListGitBoardBranches(context.Context, string, HostedRepository, int64, int) (GitBoardBranchPage, error) {
	return GitBoardBranchPage{}, ErrInvalidGitBoard
}

func (s boardHostStub) UpdateGitBoardBranch(_ context.Context, root string, repo HostedRepository, number int64, input GitBoardBranchUpdate) error {
	return s.updateBranch(root, repo, number, input)
}

func (s boardHostStub) ChangeGitBoardLabels(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardSelectionChange) (GitBoardSelectionResult, error) {
	return GitBoardSelectionResult{}, ErrInvalidGitBoard
}

func (s boardHostStub) ListGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole) ([]GitBoardPerson, error) {
	return nil, ErrInvalidGitBoard
}

func (s boardHostStub) ChangeGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole, GitBoardSelectionChange) (GitBoardSelectionResult, error) {
	return GitBoardSelectionResult{}, ErrInvalidGitBoard
}

type boardCheckoutStub func(string, string, string, PullRequestCheckoutTarget) (domain.Worktree, error)

type boardReferenceStub struct {
	boardHostStub
	read func(string, HostedRepository, GitBoardKind, int64) (GitBoardItem, error)
}

func (s boardReferenceStub) ReadGitBoardReference(_ context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64) (GitBoardItem, error) {
	return s.read(dir, repo, kind, number)
}

func TestGitBoardReferenceReadsCanonicalLinksInNativeSessions(t *testing.T) {
	calls := 0
	host := boardReferenceStub{read: func(dir string, repo HostedRepository, kind GitBoardKind, number int64) (GitBoardItem, error) {
		calls++
		if dir != "/workspace" || repo.Repository != "acme/project" || repo.Host != "github.com" ||
			repo.URL != "https://github.com/acme/project" || kind != GitBoardPullRequests || number != 17 {
			t.Fatalf("read %q %+v %s %d", dir, repo, kind, number)
		}
		return GitBoardItem{Title: "Reviewed title"}, nil
	}}
	board := NewGitBoard(nil, host)
	native := domain.SessionSnapshot{Agent: domain.AgentNative, Cwd: "/workspace"}
	github := "https://github.com/Acme/Project/pull/17/files#diff"
	item, err := board.Reference(t.Context(), native, github)
	if err != nil || item.Title != "Reviewed title" {
		t.Fatalf("reference %+v, %v", item, err)
	}
	if _, err := board.Reference(t.Context(), native, "https://github.com.example.test/acme/project/pull/17"); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("unsupported host: %v", err)
	}
	if _, err := board.Reference(t.Context(), domain.SessionSnapshot{Agent: domain.AgentCodex, Cwd: native.Cwd}, github); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("other agent: %v", err)
	}
	if calls != 1 {
		t.Fatalf("read %d times", calls)
	}
}

type boardNestedGitStub struct{ rootRepo bool }

func (s boardNestedGitStub) Toplevel(_ context.Context, dir string) (string, error) {
	if s.rootRepo && dir == "/workspace" {
		return dir, nil
	}
	return "", app.ErrNotRepository
}

func (s boardNestedGitStub) RemoteURLs(_ context.Context, dir string) ([]string, error) {
	switch dir {
	case "/workspace":
		return []string{"git@github.com:acme/root.git"}, nil
	case "/workspace/components/api":
		return []string{"git@gitlab.com:team/code.git"}, nil
	default:
		return nil, app.ErrNotRepository
	}
}

func (s boardNestedGitStub) GitCheckouts(_ context.Context, root string) ([]string, error) {
	if root != "/workspace" {
		return nil, app.ErrNotRepository
	}
	return []string{"components/api"}, nil
}

func (s boardNestedGitStub) GitCheckout(_ context.Context, root, path string) (string, error) {
	if root != "/workspace" || path != "components/api" {
		return "", app.ErrNotRepository
	}
	return "/workspace/components/api", nil
}

func (f boardCheckoutStub) AddPullRequestWorktree(_ context.Context, repo, path, branch string, target PullRequestCheckoutTarget) (domain.Worktree, error) {
	return f(repo, path, branch, target)
}

func TestGitBoardCreatesNativeWorktreeOnlyAtTheViewedRevision(t *testing.T) {
	ctx := context.Background()
	worktrees, manager, worktreeGit, _ := newTestWorktrees(t)
	head := strings.Repeat("a", 40)
	repo := HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}
	board := NewGitBoard(git, boardHostStub{detail: func() (GitBoardDetail, error) {
		return GitBoardDetail{Item: GitBoardItem{Kind: GitBoardPullRequests, Number: 17, Head: head}}, nil
	}})
	writes := 0
	wantBranch := "chamber/pr-17"
	board.WithCheckout(worktrees, boardCheckoutStub(func(root, path, branch string, target PullRequestCheckoutTarget) (domain.Worktree, error) {
		writes++
		if branch != wantBranch || target.Head != head || target.Repository != repo || target.Number != 17 {
			t.Fatalf("unexpected checkout branch %q, target %+v", branch, target)
		}
		return domain.Worktree{Repo: root, Path: path, Branch: branch, Base: target.Head}, nil
	}), manager)
	request := PullRequestCheckoutInput{Repository: repo, Number: 17, Head: strings.Repeat("b", 40)}
	if _, err := board.Checkout(ctx, "/repo", request); !errors.Is(err, app.ErrPullRequestChanged) || writes != 0 {
		t.Fatalf("stale checkout: %v, %d writes", err, writes)
	}
	request.Head = head
	request.Model, request.PermissionMode = "openrouter:model", "read-only"
	session, err := board.Checkout(ctx, "/repo", request)
	if err != nil || session.Agent != domain.AgentNative || session.Worktree == nil || session.Worktree.Base != head || writes != 1 ||
		session.Model != request.Model || session.PermissionMode != request.PermissionMode {
		t.Fatalf("checked out session %+v, %v, %d writes", session, err, writes)
	}
	wantBranch, request.Branch, request.PermissionMode = "chamber/failed", "failed", "unsupported"
	if _, err := board.Checkout(ctx, "/repo", request); !errors.Is(err, domain.ErrInvalidPermissionMode) {
		t.Fatalf("invalid setup returned %v", err)
	}
	if len(worktreeGit.removed) != 1 || worktreeGit.removed[0].Branch != wantBranch || len(worktreeGit.deletedBranches) != 1 {
		t.Fatalf("invalid setup left a worktree or branch: %+v / %v", worktreeGit.removed, worktreeGit.deletedBranches)
	}
	if sessions, err := manager.ListSessions(ctx); err != nil || len(sessions) != 1 || sessions[0].ID != session.ID {
		t.Fatalf("invalid setup left a session: %+v, %v", sessions, err)
	}
}

func TestGitBoardUsesConfiguredRemotesAndResolvesExactReferences(t *testing.T) {
	ctx := context.Background()
	git := &pullRequestGitStub{remoteURLs: []string{
		"https://user:token@github.com/Acme/Service.git", "git@github.com:acme/service.git",
		"git@gitlab.com:group/nested/service.git", "git@github.com-work:private/other.git", "https://github.com/acme/../other.git",
	}}
	freeQuery := "connection timeout"
	calls := 0
	board := NewGitBoard(git, boardHostStub{query: func(root string, q GitBoardQuery) (GitBoardPage, error) {
		calls++
		if root != "/repo" || q.Repository.Repository != "acme/service" || q.Search != freeQuery || q.Kind != GitBoardIssues {
			t.Fatalf("unexpected root %s or query %+v", root, q)
		}
		return GitBoardPage{Items: []GitBoardItem{{Number: 12, Title: "Fix timeout"}}}, nil
	}})
	repos, err := board.Repositories(ctx, "/repo/subdir")
	if err != nil || repos.Root != "/repo" || len(repos.Repositories) != 2 ||
		repos.Repositories[0].URL != "https://github.com/acme/service" || repos.Repositories[1].URL != "https://gitlab.com/group/nested/service" {
		t.Fatalf("repositories %+v, %v", repos, err)
	}
	query := GitBoardQuery{Repository: repos.Repositories[0], Kind: GitBoardIssues, State: "open", Search: freeQuery, Page: 1}
	if result, err := board.List(ctx, "/repo", query); err != nil || len(result.Items) != 1 || calls != 1 {
		t.Fatalf("result %+v, %v, %d calls", result, err, calls)
	}
	query.Repository.Repository = "acme/unrelated"
	if _, err := board.List(ctx, "/repo", query); !errors.Is(err, ErrInvalidGitBoard) || calls != 1 {
		t.Fatalf("unrelated remote: %v, %d host calls", err, calls)
	}
	kind, number, err := parseBoardSearch(repos.Repositories[1], GitBoardIssues, "https://gitlab.com/group/nested/service/-/merge_requests/27/diffs#note_18")
	if err != nil || kind != GitBoardPullRequests || number != 27 {
		t.Fatalf("MR reference %q %d, %v", kind, number, err)
	}
	if _, _, err := parseBoardSearch(repos.Repositories[0], GitBoardIssues, "https://github.com/acme/unrelated/issues/18"); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("foreign link: %v", err)
	}
	if _, number, err := parseBoardSearch(repos.Repositories[0], GitBoardIssues, `in:body "https://example.test/log"`); err != nil || number != 0 {
		t.Fatalf("URL inside a search query: %d, %v", number, err)
	}
}

func TestGitBoardReadsNestedRepositoriesThroughTheirLocalCheckout(t *testing.T) {
	for _, rootRepo := range []bool{true, false} {
		calls := 0
		host := boardHostStub{query: func(dir string, query GitBoardQuery) (GitBoardPage, error) {
			calls++
			if dir != "/workspace/components/api" || query.Repository.Repository != "team/code" || query.Repository.Checkout != "components/api" {
				t.Fatalf("host target %q %+v", dir, query.Repository)
			}
			return GitBoardPage{Items: []GitBoardItem{{Number: 12}}}, nil
		}}
		board := NewGitBoard(boardNestedGitStub{rootRepo: rootRepo}, host)
		result, err := board.Repositories(t.Context(), "/workspace")
		if err != nil || result.Root != "/workspace" || len(result.Repositories) == 0 {
			t.Fatalf("root %t; repository result %+v, %v", rootRepo, result, err)
		}
		if rootRepo && (len(result.Repositories) != 2 || result.Repositories[0].Repository != "acme/root") {
			t.Fatalf("root should remain the first choice: %+v", result.Repositories)
		}
		repo := result.Repositories[len(result.Repositories)-1]
		query := GitBoardQuery{Repository: repo, Kind: GitBoardIssues, State: "open", Page: 1}
		if _, err := board.List(t.Context(), "/workspace", query); err != nil || calls != 1 {
			t.Fatalf("nested list calls %d, error %v", calls, err)
		}
		query.Repository.Repository = "acme/root"
		if _, err := board.List(t.Context(), "/workspace", query); !errors.Is(err, ErrInvalidGitBoard) || calls != 1 {
			t.Fatalf("foreign remote calls %d, error %v", calls, err)
		}
	}
}

func TestGitBoardValidatesMergeBeforeCallingTheHost(t *testing.T) {
	repo := HostedRepository{Host: "github.com", Repository: "acme/service"}
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}
	var calls int
	board := NewGitBoard(git, boardHostStub{update: func(root string, target HostedRepository, kind GitBoardKind, number int64, change GitBoardUpdate) (GitBoardItem, error) {
		calls++
		if root != "/repo" || target.Host != repo.Host || target.Repository != repo.Repository || kind != GitBoardPullRequests ||
			number != 17 || change.Head != strings.Repeat("a", 40) || change.BaseBranch != "main" || change.MergeMethod != "squash" {
			t.Fatalf("merge forwarded as %s %+v %q %d %+v", root, target, kind, number, change)
		}
		return GitBoardItem{Number: number, State: "merged"}, nil
	}})
	merge := GitBoardUpdate{Action: "merge", Head: strings.Repeat("A", 40), BaseBranch: "main", MergeMethod: "squash"}
	for _, tc := range []struct {
		repo   HostedRepository
		kind   GitBoardKind
		change GitBoardUpdate
	}{
		{HostedRepository{Host: "github.com", Repository: "acme/other"}, GitBoardPullRequests, merge},
		{repo, GitBoardIssues, merge},
		{repo, GitBoardPullRequests, GitBoardUpdate{Action: "merge", Head: "short", BaseBranch: "main", MergeMethod: "squash"}},
		{repo, GitBoardPullRequests, GitBoardUpdate{Action: "merge", Head: merge.Head, BaseBranch: "main", MergeMethod: "project"}},
		{repo, GitBoardPullRequests, GitBoardUpdate{Action: "close", Head: merge.Head}},
	} {
		if _, err := board.Update(t.Context(), "/repo", tc.repo, tc.kind, 17, tc.change); !errors.Is(err, ErrInvalidGitBoard) || calls != 0 {
			t.Fatalf("invalid update %+v forwarded: %v, calls %d", tc.change, err, calls)
		}
	}
	if item, err := board.Update(t.Context(), "/repo", repo, GitBoardPullRequests, 17, merge); err != nil || calls != 1 || item.State != "merged" {
		t.Fatalf("merge result %+v, %v, calls %d", item, err, calls)
	}
}

func TestGitBoardValidatesBranchUpdatesBeforeCallingTheHost(t *testing.T) {
	gitlab := HostedRepository{Host: "gitlab.com", Repository: "acme/service"}
	git := &pullRequestGitStub{remoteURLs: []string{"git@gitlab.com:acme/service.git"}}
	head := strings.Repeat("a", 40)
	calls := 0
	board := NewGitBoard(git, boardHostStub{updateBranch: func(root string, repo HostedRepository, number int64, input GitBoardBranchUpdate) error {
		calls++
		if root != "/repo" || repo.Host != gitlab.Host || repo.Repository != gitlab.Repository || number != 17 ||
			input != (GitBoardBranchUpdate{Method: "rebase", Head: head, BaseBranch: "release/main"}) {
			t.Fatalf("forwarded branch update %s %+v %d %+v", root, repo, number, input)
		}
		return nil
	}})
	for _, tc := range []struct {
		repo HostedRepository
		kind GitBoardKind
		in   GitBoardBranchUpdate
	}{
		{gitlab, GitBoardPullRequests, GitBoardBranchUpdate{Method: "update", Head: head, BaseBranch: "main"}},
		{gitlab, GitBoardPullRequests, GitBoardBranchUpdate{Method: "rebase", Head: "short", BaseBranch: "main"}},
		{gitlab, GitBoardPullRequests, GitBoardBranchUpdate{Method: "rebase", Head: head, BaseBranch: "../main"}},
		{gitlab, GitBoardIssues, GitBoardBranchUpdate{Method: "rebase", Head: head, BaseBranch: "main"}},
		{HostedRepository{Host: "gitlab.com", Repository: "acme/other"}, GitBoardPullRequests, GitBoardBranchUpdate{Method: "rebase", Head: head, BaseBranch: "main"}},
	} {
		if err := board.UpdateBranch(t.Context(), "/repo", tc.repo, tc.kind, 17, tc.in); !errors.Is(err, ErrInvalidGitBoard) || calls != 0 {
			t.Fatalf("invalid branch update %+v, %v, host calls %d", tc.in, err, calls)
		}
	}
	input := GitBoardBranchUpdate{Method: "rebase", Head: strings.ToUpper(head), BaseBranch: "release/main"}
	if err := board.UpdateBranch(t.Context(), "/repo", gitlab, GitBoardPullRequests, 17, input); err != nil || calls != 1 {
		t.Fatalf("branch update %v, host calls %d", err, calls)
	}
}
