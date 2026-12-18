package githost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fullBoardHostStub struct {
	boardHostStub
	branches    GitBoardBranchPage
	labels      []GitBoardLabel
	people      []GitBoardPerson
	selResult   GitBoardSelectionResult
	updatedItem GitBoardItem
	branchErr   error
	updateErr   error
	activity    PullRequestActivityPage
	pubReceipt  PullRequestPublicationReceipt
	pubErr      error
	commentItem *PullRequestActivityItem
	groupItems  map[string]GitBoardPage
}

func (h *fullBoardHostStub) ListGitBoardItems(ctx context.Context, root string, query GitBoardQuery) (GitBoardPage, error) {
	if p, ok := h.groupItems[query.Repository.Repository]; ok {
		return p, nil
	}
	return h.boardHostStub.ListGitBoardItems(ctx, root, query)
}

func (h *fullBoardHostStub) ListGitBoardBranches(context.Context, string, HostedRepository, int64, int) (GitBoardBranchPage, error) {
	return h.branches, nil
}

func (h *fullBoardHostStub) ListGitBoardLabels(context.Context, string, HostedRepository) ([]GitBoardLabel, error) {
	return h.labels, nil
}

func (h *fullBoardHostStub) ChangeGitBoardLabels(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardSelectionChange) (GitBoardSelectionResult, error) {
	return h.selResult, nil
}

func (h *fullBoardHostStub) ListGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole) ([]GitBoardPerson, error) {
	return h.people, nil
}

func (h *fullBoardHostStub) ChangeGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole, GitBoardSelectionChange) (GitBoardSelectionResult, error) {
	return h.selResult, nil
}

func (h *fullBoardHostStub) UpdateGitBoardBranch(context.Context, string, HostedRepository, int64, GitBoardBranchUpdate) error {
	return h.branchErr
}

func (h *fullBoardHostStub) UpdateGitBoardItem(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardUpdate) (GitBoardItem, error) {
	return h.updatedItem, h.updateErr
}

func (h *fullBoardHostStub) ReadGitBoardActivity(context.Context, string, HostedRepository, GitBoardKind, int64, int) (PullRequestActivityPage, error) {
	return h.activity, nil
}

func (h *fullBoardHostStub) PublishGitBoardDiscussion(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardDiscussionInput) (PullRequestPublicationReceipt, error) {
	return h.pubReceipt, h.pubErr
}

func (h *fullBoardHostStub) ChangeGitBoardComment(context.Context, string, HostedRepository, GitBoardKind, int64, PullRequestCommentChange) (*PullRequestActivityItem, error) {
	return h.commentItem, nil
}

type fakeBoardPubJournal struct {
	records map[string]*PullRequestPublicationRecord
}

func (j *fakeBoardPubJournal) Load(_ context.Context, url, key string) (*PullRequestPublicationRecord, error) {
	return j.records[url+"|"+key], nil
}

func (j *fakeBoardPubJournal) Reserve(_ context.Context, url, key, fingerprint string) (bool, error) {
	if _, ok := j.records[url+"|"+key]; ok {
		return false, nil
	}
	j.records[url+"|"+key] = &PullRequestPublicationRecord{
		Fingerprint: fingerprint,
		Receipt:     PullRequestPublicationReceipt{Status: "pending"},
	}
	return true, nil
}

func (j *fakeBoardPubJournal) Finish(_ context.Context, url, key string, r PullRequestPublicationReceipt) error {
	if rec, ok := j.records[url+"|"+key]; ok {
		rec.Receipt = r
	} else {
		j.records[url+"|"+key] = &PullRequestPublicationRecord{Receipt: r}
	}
	return nil
}

func TestGitBoardDetailBranchesLabelsPeopleUpdateAndDiscussions(t *testing.T) {
	ctx := context.Background()
	repo := HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
	git := &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}
	head := strings.Repeat("a", 40)

	host := &fullBoardHostStub{
		boardHostStub: boardHostStub{
			detail: func() (GitBoardDetail, error) {
				return GitBoardDetail{Item: GitBoardItem{Kind: GitBoardPullRequests, Number: 12, Title: "PR", Head: head}}, nil
			},
		},
		branches:    GitBoardBranchPage{Branches: []string{"main", "release"}},
		labels:      []GitBoardLabel{{Name: "bug"}},
		people:      []GitBoardPerson{{Username: "alice"}},
		selResult:   GitBoardSelectionResult{Item: GitBoardItem{Number: 1, Labels: []string{"bug"}}},
		updatedItem: GitBoardItem{Number: 12, Title: "Updated"},
		activity:    PullRequestActivityPage{Items: []PullRequestActivityItem{{ID: "c1", Body: "hello"}}},
		pubReceipt:  PullRequestPublicationReceipt{Status: "published", URL: "https://github.com/acme/service/pull/12#issuecomment-1"},
		commentItem: &PullRequestActivityItem{ID: "c1", Body: "edited"},
		groupItems: map[string]GitBoardPage{
			"acme/service": {Items: []GitBoardItem{{Number: 12, Updated: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}}},
		},
	}

	board := NewGitBoard(git, host)

	// Detail & Branches.
	if _, err := board.Detail(ctx, "/repo", repo, "bogus", 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("bad kind Detail = %v", err)
	}
	if d, err := board.Detail(ctx, "/repo", repo, GitBoardPullRequests, 12); err != nil || d.Item.Number != 12 {
		t.Fatalf("Detail = %+v, %v", d, err)
	}
	if _, err := board.Branches(ctx, "/repo", repo, GitBoardIssues, 12, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Branches issue = %v", err)
	}
	if br, err := board.Branches(ctx, "/repo", repo, GitBoardPullRequests, 12, 1); err != nil || len(br.Branches) != 2 {
		t.Fatalf("Branches = %+v, %v", br, err)
	}

	// UpdateBranch.
	if err := board.UpdateBranch(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardBranchUpdate{Method: "update", Head: "bad", BaseBranch: "main"}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("UpdateBranch bad head = %v", err)
	}
	if err := board.UpdateBranch(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardBranchUpdate{Method: "invalid", Head: head, BaseBranch: "main"}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("UpdateBranch bad method = %v", err)
	}
	if err := board.UpdateBranch(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardBranchUpdate{Method: "update", Head: head, BaseBranch: "main"}); err != nil {
		t.Fatalf("UpdateBranch ok = %v", err)
	}

	// Labels & People.
	if labels, err := board.Labels(ctx, "/repo", repo); err != nil || len(labels) != 1 {
		t.Fatalf("Labels = %+v, %v", labels, err)
	}
	if _, err := board.ChangeLabels(ctx, "/repo", repo, GitBoardIssues, 0, GitBoardSelectionChange{}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangeLabels bad num = %v", err)
	}
	if _, err := board.ChangeLabels(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardSelectionChange{Add: []string{"\n"}}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangeLabels bad name = %v", err)
	}
	if res, err := board.ChangeLabels(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardSelectionChange{Add: []string{"bug"}}); err != nil || len(res.Item.Labels) != 1 {
		t.Fatalf("ChangeLabels ok = %+v, %v", res, err)
	}
	if _, err := board.People(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardReviewers); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("People mismatched role = %v", err)
	}
	if ppl, err := board.People(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardAssignees); err != nil || len(ppl) != 1 {
		t.Fatalf("People ok = %+v, %v", ppl, err)
	}
	if _, err := board.ChangePeople(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardAssignees, GitBoardSelectionChange{Add: []string{"bad user"}}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangePeople space = %v", err)
	}
	if _, err := board.ChangePeople(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardAssignees, GitBoardSelectionChange{Add: []string{"alice"}}); err != nil {
		t.Fatalf("ChangePeople ok = %v", err)
	}

	// Update actions: edit, close, reopen, draft, ready, retarget, merge, dequeue, auto-merge, cancel-auto-merge.
	rev := hex.EncodeToString(sha256.New().Sum(nil))
	if _, err := board.Update(ctx, "/repo", repo, GitBoardIssues, 12, GitBoardUpdate{Action: "edit", Title: "New", Revision: rev}); err != nil {
		t.Fatalf("Update edit = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardIssues, 12, GitBoardUpdate{Action: "edit", Title: "", Revision: rev}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Update edit empty = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardIssues, 12, GitBoardUpdate{Action: "close", Reason: "completed"}); err != nil {
		t.Fatalf("Update close issue = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardIssues, 12, GitBoardUpdate{Action: "close"}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Update close issue missing reason = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "reopen"}); err != nil {
		t.Fatalf("Update reopen PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "draft"}); err != nil {
		t.Fatalf("Update draft PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "retarget", BaseBranch: "main", TargetBranch: "release"}); err != nil {
		t.Fatalf("Update retarget PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "merge", Head: head, BaseBranch: "main", MergeMethod: "squash"}); err != nil {
		t.Fatalf("Update merge PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "dequeue", Head: head, BaseBranch: "main", QueueEntry: "qe-1"}); err != nil {
		t.Fatalf("Update dequeue PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "auto-merge", Head: head, BaseBranch: "main", MergeMethod: "rebase"}); err != nil {
		t.Fatalf("Update auto-merge PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "cancel-auto-merge", Head: head, BaseBranch: "main", AutoMergeAt: "2026-12-18T12:00:00Z"}); err != nil {
		t.Fatalf("Update cancel-auto-merge PR = %v", err)
	}
	if _, err := board.Update(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardUpdate{Action: "bogus"}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Update bogus = %v", err)
	}
	if got := (GitBoardItem{Title: "T", Body: "B"}).TextRevision(); len(got) != 64 {
		t.Fatalf("TextRevision len = %d", len(got))
	}

	// Discussions without WithDiscussions fail.
	if _, err := board.Activity(ctx, "/repo", repo, GitBoardPullRequests, 12, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Activity before WithDiscussions = %v", err)
	}
	journal := &fakeBoardPubJournal{records: map[string]*PullRequestPublicationRecord{}}
	act := NewPullRequestActivity(nil, nil)
	board.WithDiscussions(host, journal, act)

	if _, err := board.Activity(ctx, "/repo", repo, GitBoardPullRequests, 12, 0); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Activity page 0 = %v", err)
	}
	if page, err := board.Activity(ctx, "/repo", repo, GitBoardPullRequests, 12, 1); err != nil || len(page.Items) != 1 {
		t.Fatalf("Activity ok = %+v, %v", page, err)
	}
	key := strings.Repeat("a", 32)
	if rec, err := board.PublishDiscussion(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardDiscussionInput{
		Key: key, Action: PullRequestComment, Body: "Looks good",
	}); err != nil || rec.Status != "published" {
		t.Fatalf("PublishDiscussion = %+v, %v", rec, err)
	}
	if rec, err := board.DiscussionStatus(ctx, "/repo", repo, GitBoardPullRequests, 12, key); err != nil || rec.Status != "published" {
		t.Fatalf("DiscussionStatus = %+v, %v", rec, err)
	}
	// Stale & error branches in PublishDiscussion.
	host.pubErr = app.ErrPullRequestChanged
	if rec, err := board.PublishDiscussion(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardDiscussionInput{
		Key: strings.Repeat("b", 32), Action: PullRequestComment, Body: "Hi",
	}); err != nil || rec.Status != "stale" {
		t.Fatalf("PublishDiscussion stale = %+v, %v", rec, err)
	}
	host.pubErr = errors.New("host down")
	if rec, err := board.PublishDiscussion(ctx, "/repo", repo, GitBoardPullRequests, 12, GitBoardDiscussionInput{
		Key: strings.Repeat("c", 32), Action: PullRequestComment, Body: "Hi",
	}); err != nil || rec.Status != "rejected" {
		t.Fatalf("PublishDiscussion err = %+v, %v", rec, err)
	}
	host.pubErr = nil
	editedBody := "edited"
	if item, err := board.ChangeComment(ctx, "/repo", repo, GitBoardPullRequests, 12, PullRequestCommentChange{
		ID: "c1", Body: &editedBody, Version: rev,
	}); err != nil || item == nil || item.Body != "edited" {
		t.Fatalf("ChangeComment = %+v, %v", item, err)
	}

	// Group listing on single repo returns ErrInvalidGitBoard.
	if _, err := board.List(ctx, "/repo", GitBoardQuery{Kind: GitBoardPullRequests, State: "open", Page: 1, All: true}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("List All single repo = %v, want ErrInvalidGitBoard", err)
	}

	// GitContextSourcesFromMessage & MatchesRemote.
	msg := "Check https://github.com/acme/service/issues/5" + app.GitReferenceContext + `[{"url":"https://github.com/acme/service/issues/5","title":"Bug","kind":"issue","number":5,"repository":"acme/service","host":"github.com"}]`
	sources := GitContextSourcesFromMessage(msg)
	if len(sources) != 1 || sources[0].Number != 5 {
		t.Fatalf("GitContextSourcesFromMessage = %+v", sources)
	}
	if len(GitContextSourcesFromMessage("no refs")) != 0 {
		t.Fatal("expected empty sources")
	}
	if !repo.MatchesRemote("git@github.com:ACME/service.git") || repo.MatchesRemote("git@github.com:other/repo.git") {
		t.Fatal("unexpected MatchesRemote")
	}
}

type nestedGitStub struct {
	topErr    error
	checkouts []string
	remotes   map[string][]string
	patchErr  error
	patchOut  []app.PullRequestFile
}

func (g *nestedGitStub) Toplevel(_ context.Context, dir string) (string, error) {
	if g.topErr != nil {
		return "", g.topErr
	}
	return dir, nil
}
func (g *nestedGitStub) RemoteURLs(_ context.Context, dir string) ([]string, error) {
	return g.remotes[dir], nil
}
func (g *nestedGitStub) ParsePullRequestPatch(context.Context, string, string) ([]app.PullRequestFile, error) {
	return g.patchOut, g.patchErr
}
func (g *nestedGitStub) GitCheckouts(context.Context, string) ([]string, error) {
	return g.checkouts, nil
}
func (g *nestedGitStub) GitCheckout(_ context.Context, root, rel string) (string, error) {
	return root + "/" + rel, nil
}

type groupBoardHostStub struct {
	fullBoardHostStub
	groupPage GitBoardPage
	groupErr  error
}

func (h *groupBoardHostStub) ListGitBoardGroup(context.Context, string, []HostedRepository, GitBoardQuery, int64) (GitBoardPage, error) {
	return h.groupPage, h.groupErr
}

type prActivityHostStub struct {
	page PullRequestActivityPage
	item *PullRequestActivityItem
}

func (h *prActivityHostStub) ReadPullRequestActivity(context.Context, string, app.PullRequestRef, int) (PullRequestActivityPage, error) {
	return h.page, nil
}
func (h *prActivityHostStub) ChangePullRequestComment(context.Context, string, app.PullRequestRef, PullRequestCommentChange) (*PullRequestActivityItem, error) {
	return h.item, nil
}

type prPublisherStub struct {
	receipt PullRequestPublicationReceipt
}

func (p *prPublisherStub) PublishPullRequest(context.Context, string, app.PullRequestSubject, PullRequestPublicationAction, string) PullRequestPublicationReceipt {
	return p.receipt
}
func (p *prPublisherStub) ReplyPullRequest(context.Context, string, app.PullRequestRef, PullRequestReplyInput) PullRequestPublicationReceipt {
	return p.receipt
}

type sessionPubJournal struct {
	records map[string]*PullRequestPublicationRecord
}

func (j *sessionPubJournal) Load(_ context.Context, id domain.SessionID, key string) (*PullRequestPublicationRecord, error) {
	return j.records[string(id)+"|"+key], nil
}
func (j *sessionPubJournal) Reserve(_ context.Context, id domain.SessionID, key, fp string) (bool, error) {
	k := string(id) + "|" + key
	if _, ok := j.records[k]; ok {
		return false, nil
	}
	j.records[k] = &PullRequestPublicationRecord{Fingerprint: fp, Receipt: PullRequestPublicationReceipt{Status: "pending"}}
	return true, nil
}
func (j *sessionPubJournal) Finish(_ context.Context, id domain.SessionID, key string, r PullRequestPublicationReceipt) error {
	k := string(id) + "|" + key
	if rec, ok := j.records[k]; ok {
		rec.Receipt = r
	} else {
		j.records[k] = &PullRequestPublicationRecord{Receipt: r}
	}
	return nil
}

func TestGitBoardGroupNestedPRAndActivityFlows(t *testing.T) {
	ctx := context.Background()
	m, _, _, _ := newArchiveManager(t)
	s, err := m.CreateSession(ctx, domain.AgentNative, "/workspace")
	if err != nil {
		t.Fatal(err)
	}

	ngit := &nestedGitStub{
		topErr:    app.ErrNotRepository,
		checkouts: []string{"svc-a", "svc-gl"},
		remotes: map[string][]string{
			"/workspace/svc-a":  {"https://github.com/acme/svc-a.git"},
			"/workspace/svc-gl": {"https://gitlab.com/acme/svc-gl.git"},
		},
		patchOut: []app.PullRequestFile{{Path: "main.go", Diff: "+ok"}},
	}

	// Group listing: non-group host returns ErrPullRequestUnavailable; group host succeeds and excludes GitLab.
	plainBoard := NewGitBoard(ngit, &fullBoardHostStub{})
	if _, err := plainBoard.List(ctx, "/workspace", GitBoardQuery{Kind: GitBoardPullRequests, State: "open", Page: 1, All: true}); !errors.Is(err, app.ErrPullRequestUnavailable) {
		t.Fatalf("plainBoard listGroup = %v", err)
	}
	groupHost := &groupBoardHostStub{
		groupPage: GitBoardPage{Items: []GitBoardItem{{Kind: GitBoardPullRequests, Number: 9, Title: "Group PR"}}},
	}
	groupBoard := NewGitBoard(ngit, groupHost)
	gp, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{Kind: GitBoardPullRequests, State: "open", Page: 1, All: true})
	if err != nil || len(gp.Items) != 1 || len(gp.Excluded) != 1 {
		t.Fatalf("groupBoard List = %+v, %v", gp, err)
	}
	// Group link search valid & invalid.
	if _, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{
		Kind: GitBoardPullRequests, State: "open", Page: 1, All: true, Search: "https://github.com/acme/svc-a/pull/9",
	}); err != nil {
		t.Fatalf("groupBoard link search = %v", err)
	}
	if _, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{
		Kind: GitBoardPullRequests, State: "open", Page: 1, All: true, Search: "https://github.com/other/repo/pull/9",
	}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("groupBoard foreign link = %v", err)
	}
	if _, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{
		Kind: GitBoardPullRequests, State: "open", Page: 1, All: true, Repository: HostedRepository{Host: "github.com", Repository: "acme/svc-a"},
	}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("groupBoard with repo = %v", err)
	}

	// Single-repo exact search by #number, !number, link, and GitLab comma label rejection.
	glRepo := HostedRepository{Host: "gitlab.com", Repository: "acme/svc-gl", Checkout: "svc-gl"}
	if _, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{
		Kind: GitBoardIssues, State: "open", Page: 1, Repository: glRepo, Labels: []string{"a,b"},
	}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("gitlab comma label = %v", err)
	}
	groupHost.detail = func() (GitBoardDetail, error) {
		return GitBoardDetail{Item: GitBoardItem{Kind: GitBoardPullRequests, Number: 42}}, nil
	}
	if p, err := groupBoard.List(ctx, "/workspace", GitBoardQuery{
		Kind: GitBoardIssues, State: "open", Page: 1, Repository: glRepo, Search: "!42",
	}); err != nil || !p.Exact || len(p.Items) != 1 {
		t.Fatalf("exact !42 = %+v, %v", p, err)
	}
	if _, _, err := parseBoardSearch(glRepo, GitBoardPullRequests, "#7"); err != nil {
		t.Fatalf("parseBoardSearch gitlab #7 = %v", err)
	}
	if _, _, err := parseBoardSearch(glRepo, GitBoardPullRequests, "https://github.com/other/repo/pull/1"); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("parseBoardSearch foreign = %v", err)
	}

	// PullRequests against nested checkout + Selected mismatch + oversized/incomplete errors.
	prHost := pullRequestReaderFunc(func(_ context.Context, _ string, _ app.PullRequestRef) (app.PullRequestMetadata, string, error) {
		return app.PullRequestMetadata{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), State: "open", ChangedFiles: 1}, "diff", nil
	})
	pulls := NewPullRequests(m, ngit, prHost)
	const prURL = "https://github.com/acme/svc-a/pull/7"
	prev, err := pulls.Preview(ctx, s.ID, prURL)
	if err != nil || prev.Root != "/workspace/svc-a" {
		t.Fatalf("nested Preview = %+v, %v", prev, err)
	}
	if _, err := pulls.Selected(ctx, s.ID, app.PullRequestSelection{URL: prURL, Snapshot: "wrong"}); !errors.Is(err, app.ErrPullRequestChanged) {
		t.Fatalf("Selected mismatch = %v", err)
	}
	var nilPulls *PullRequests
	if _, err := nilPulls.Selected(ctx, s.ID, app.PullRequestSelection{URL: prURL}); !errors.Is(err, app.ErrPullRequestUnavailable) {
		t.Fatalf("nil Selected = %v", err)
	}
	oversized := NewPullRequests(m, ngit, pullRequestReaderFunc(func(context.Context, string, app.PullRequestRef) (app.PullRequestMetadata, string, error) {
		return app.PullRequestMetadata{ChangedFiles: app.MaxChangeSnapshotFiles + 1}, "diff", nil
	}))
	if _, err := oversized.Preview(ctx, s.ID, prURL); !errors.Is(err, app.ErrLargeChangeSnapshot) {
		t.Fatalf("oversized = %v", err)
	}
	incomplete := NewPullRequests(m, ngit, pullRequestReaderFunc(func(context.Context, string, app.PullRequestRef) (app.PullRequestMetadata, string, error) {
		return app.PullRequestMetadata{ChangedFiles: 2}, "diff", nil
	}))
	if _, err := incomplete.Preview(ctx, s.ID, prURL); !errors.Is(err, app.ErrPullRequestUnavailable) {
		t.Fatalf("incomplete = %v", err)
	}

	// PullRequestActivity Read + Change + validation errors.
	actHost := &prActivityHostStub{
		page: PullRequestActivityPage{Items: []PullRequestActivityItem{{ID: "c1", Body: "hi"}}},
		item: &PullRequestActivityItem{ID: "c1", Body: "updated"},
	}
	activity := NewPullRequestActivity(pulls, actHost)
	if _, err := activity.Read(ctx, s.ID, prURL, 0); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("activity page 0 = %v", err)
	}
	if pg, err := activity.Read(ctx, s.ID, prURL, 1); err != nil || len(pg.Items) != 1 {
		t.Fatalf("activity Read = %+v, %v", pg, err)
	}
	if _, err := activity.Change(ctx, s.ID, PullRequestCommentChange{URL: prURL, ID: "c1", Version: "bad"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("activity Change bad version = %v", err)
	}
	emptyBody := "   "
	ver := strings.Repeat("f", 64)
	if _, err := activity.Change(ctx, s.ID, PullRequestCommentChange{URL: prURL, ID: "c1", Version: ver, Body: &emptyBody}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("activity Change empty body = %v", err)
	}
	newBody := "updated"
	if it, err := activity.Change(ctx, s.ID, PullRequestCommentChange{URL: prURL, ID: "c1", Version: ver, Body: &newBody}); err != nil || it.Body != "updated" {
		t.Fatalf("activity Change ok = %+v, %v", it, err)
	}

	// PullRequestPublications Status, Reply, Publish, validation errors.
	sJournal := &sessionPubJournal{records: map[string]*PullRequestPublicationRecord{}}
	pubs := NewPullRequestPublications(pulls, nil, &prPublisherStub{receipt: PullRequestPublicationReceipt{Status: "published"}}, sJournal)
	pubKey := strings.Repeat("d", 32)
	if st, err := pubs.Status(ctx, s.ID, pubKey); err != nil || st.Status != "not-started" {
		t.Fatalf("Status not-started = %+v, %v", st, err)
	}
	if _, err := pubs.Status(ctx, s.ID, "short"); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Status invalid key = %v", err)
	}
	if _, err := pubs.Reply(ctx, s.ID, PullRequestReplyInput{Key: pubKey, URL: prURL, Comment: "", Body: "ok"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Reply missing comment = %v", err)
	}
	if _, err := pubs.Reply(ctx, s.ID, PullRequestReplyInput{Key: pubKey, URL: prURL, Comment: "c1", Body: "  "}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Reply empty body = %v", err)
	}
	if rec, err := pubs.Reply(ctx, s.ID, PullRequestReplyInput{Key: pubKey, URL: prURL, Comment: "c1", Body: "Done"}); err != nil || rec.Status != "published" {
		t.Fatalf("Reply ok = %+v, %v", rec, err)
	}
	if _, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: "bad", Action: PullRequestComment, Body: "x"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Publish bad key = %v", err)
	}
	if _, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: strings.Repeat("e", 32), Action: "bogus", Body: "x"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Publish bogus action = %v", err)
	}
}

type errWatchRepo struct{ listErr error }

func (e errWatchRepo) Save(context.Context, GitBoardMergeWatch) error         { return nil }
func (e errWatchRepo) Stop(context.Context, string, int64) error              { return nil }
func (e errWatchRepo) Take(context.Context, GitBoardMergeWatch) (bool, error) { return false, nil }
func (e errWatchRepo) List(context.Context) ([]GitBoardMergeWatch, error)     { return nil, e.listErr }

func TestGitHostRemainingCoverage(t *testing.T) {
	ctx := context.Background()
	// GitBoardItemURL for GitHub & GitLab issues/PRs.
	gh := HostedRepository{Host: "github.com", Repository: "acme/x", URL: "https://github.com/acme/x"}
	gl := HostedRepository{Host: "gitlab.com", Repository: "acme/x", URL: "https://gitlab.com/acme/x"}
	if u := GitBoardItemURL(gh, GitBoardIssues, 3); u != "https://github.com/acme/x/issues/3" {
		t.Fatalf("gh issue url = %q", u)
	}
	if u := GitBoardItemURL(gl, GitBoardIssues, 4); u != "https://gitlab.com/acme/x/-/issues/4" {
		t.Fatalf("gl issue url = %q", u)
	}
	if u := GitBoardItemURL(gl, GitBoardPullRequests, 5); u != "https://gitlab.com/acme/x/-/merge_requests/5" {
		t.Fatalf("gl mr url = %q", u)
	}

	// Watch loop error callback + cancellation.
	wctx, cancel := context.WithCancel(ctx)
	var logged error
	w := NewGitBoardMergeWatcher(errWatchRepo{listErr: errors.New("db err")}, nil, nil)
	w.Watch(wctx, 5*time.Millisecond, func(err error) {
		logged = err
		cancel()
	})
	if logged == nil {
		t.Fatal("expected Watch to log list error")
	}

	// Publish happy path + idempotent replay + conflict + closed PR verdict + request-changes validation.
	m, _, _, _ := newArchiveManager(t)
	s, err := m.CreateSession(ctx, domain.AgentNative, "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	ngit := &nestedGitStub{
		topErr:    app.ErrNotRepository,
		checkouts: []string{"svc-a"},
		remotes:   map[string][]string{"/workspace/svc-a": {"https://github.com/acme/svc-a.git"}},
		patchOut:  []app.PullRequestFile{{Path: "a.go", Diff: "+1"}},
	}
	prState := "open"
	pulls := NewPullRequests(m, ngit, pullRequestReaderFunc(func(context.Context, string, app.PullRequestRef) (app.PullRequestMetadata, string, error) {
		return app.PullRequestMetadata{Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40), State: prState, ChangedFiles: 1}, "diff", nil
	}))
	const prURL = "https://github.com/acme/svc-a/pull/7"
	prev, err := pulls.Preview(ctx, s.ID, prURL)
	if err != nil {
		t.Fatal(err)
	}
	sJournal := &sessionPubJournal{records: map[string]*PullRequestPublicationRecord{}}
	pubs := NewPullRequestPublications(pulls, nil, &prPublisherStub{receipt: PullRequestPublicationReceipt{Status: "published"}}, sJournal)
	sel := &app.PullRequestSelection{URL: prURL, Snapshot: prev.Snapshot}
	k1 := strings.Repeat("1", 32)
	rec, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: k1, Action: PullRequestApprove, Body: "LGTM", PullRequest: sel})
	if err != nil || rec.Status != "published" {
		t.Fatalf("Publish approve = %+v, %v", rec, err)
	}
	// Replay same key + same payload returns cached receipt.
	rec2, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: k1, Action: PullRequestApprove, Body: "LGTM", PullRequest: sel})
	if err != nil || rec2.Status != "published" {
		t.Fatalf("Publish replay = %+v, %v", rec2, err)
	}
	// Replay same key + different payload returns ErrPullRequestPublicationConflict.
	if _, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: k1, Action: PullRequestComment, Body: "Different", PullRequest: sel}); !errors.Is(err, ErrPullRequestPublicationConflict) {
		t.Fatalf("Publish fingerprint mismatch = %v", err)
	}
	// RequestChanges with empty body rejected.
	if _, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: strings.Repeat("2", 32), Action: PullRequestRequestChanges, Body: "", PullRequest: sel}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Publish empty request-changes = %v", err)
	}
	// Verdict on closed PR rejected.
	prState = "closed"
	if _, err := pubs.Publish(ctx, s.ID, PullRequestPublicationInput{Key: strings.Repeat("3", 32), Action: PullRequestApprove, Body: "LGTM", PullRequest: sel}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("Publish closed PR verdict = %v", err)
	}

	// Board target errors: unknown remote, missing checkout, empty repo in non-git root, invalid detail/branches/labels/people args.
	board := NewGitBoard(ngit, &fullBoardHostStub{})
	if _, err := board.Detail(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a"}, GitBoardIssues, 0); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Detail 0 = %v", err)
	}
	if _, err := board.Detail(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a"}, GitBoardIssues, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Detail missing checkout = %v", err)
	}
	if _, err := board.Detail(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/missing", Checkout: "svc-a"}, GitBoardIssues, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Detail unknown remote = %v", err)
	}
	if _, err := board.Branches(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "svc-a"}, GitBoardIssues, 1, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Branches issues = %v", err)
	}
	if _, err := board.Labels(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/missing", Checkout: "svc-a"}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Labels unknown remote = %v", err)
	}
	if _, err := board.People(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "svc-a"}, GitBoardIssues, 0, GitBoardAssignees); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("People num 0 = %v", err)
	}
	if _, err := board.ChangePeople(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "svc-a"}, GitBoardIssues, 1, GitBoardReviewers, GitBoardSelectionChange{}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangePeople reviewers on issue = %v", err)
	}
}

func TestGitHostExtraErrorPaths(t *testing.T) {
	ctx := context.Background()
	// remoteHostAndPath formats.
	for _, raw := range []string{
		"git@github.com:acme/repo.git",
		"ssh://git@gitlab.com:22/group/sub/repo.git",
		"https://github.com/acme/repo.git",
		"not-a-url",
	} {
		_, _ = remoteHostAndPath(raw)
	}

	// PullRequests target error branches: invalid URL, missing session, archived session, non-git dir.
	m, _, _, _ := newArchiveManager(t)
	s, err := m.CreateSession(ctx, domain.AgentNative, "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	pulls := NewPullRequests(m, &pullRequestGitStub{remoteURLs: nil}, nil)
	if _, err := pulls.Preview(ctx, s.ID, "http://bad"); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("bad url = %v", err)
	}
	if _, err := pulls.Preview(ctx, "missing", "https://github.com/acme/repo/pull/1"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("missing session = %v", err)
	}
	if _, err := pulls.ReferencePreview(ctx, "missing", "https://github.com/acme/repo/pull/1"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("ref preview missing = %v", err)
	}
	if _, err := pulls.ReferencePreview(ctx, s.ID, "http://bad"); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("ref preview bad url = %v", err)
	}
	if _, err := m.ArchiveSession(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pulls.Preview(ctx, s.ID, "https://github.com/acme/repo/pull/1"); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("archived session = %v", err)
	}

	// GitBoard List invalid query combinations.
	board := NewGitBoard(&pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/repo.git"}}, &fullBoardHostStub{})
	for _, q := range []GitBoardQuery{
		{Kind: "bogus", State: "open", Page: 1},
		{Kind: GitBoardIssues, State: "merged", Page: 1},
		{Kind: GitBoardIssues, State: "open", Page: 0},
		{Kind: GitBoardIssues, State: "open", Page: 1, People: "review"},
		{Kind: GitBoardIssues, State: "open", Page: 1, Labels: []string{"bad\nlabel"}},
	} {
		if _, err := board.List(ctx, "/repo", q); !errors.Is(err, ErrInvalidGitBoard) {
			t.Errorf("List(%+v) = %v, want ErrInvalidGitBoard", q, err)
		}
	}
	if _, err := board.Repositories(ctx, ""); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Repositories empty dir = %v", err)
	}
	// DiscussionStatus invalid key and Reply invalid URL/key.
	act := NewPullRequestActivity(nil, nil)
	journal := &fakeBoardPubJournal{records: map[string]*PullRequestPublicationRecord{}}
	board.WithDiscussions(&fullBoardHostStub{}, journal, act)
	ghRepo := HostedRepository{Host: "github.com", Repository: "acme/repo"}
	if _, err := board.DiscussionStatus(ctx, "/repo", ghRepo, GitBoardPullRequests, 1, "bad"); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("DiscussionStatus bad key = %v", err)
	}
	if _, err := board.PublishDiscussion(ctx, "/repo", ghRepo, GitBoardIssues, 1, GitBoardDiscussionInput{Key: "bad", Action: PullRequestComment, Body: "hi"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("PublishDiscussion bad key = %v", err)
	}
	if _, err := board.ChangeComment(ctx, "/repo", ghRepo, GitBoardIssues, 1, PullRequestCommentChange{ID: "c1", Version: "bad"}); !errors.Is(err, app.ErrInvalidPullRequest) {
		t.Fatalf("ChangeComment bad version = %v", err)
	}
}

func TestGitHostBoardErrorBranches(t *testing.T) {
	ctx := context.Background()
	ngit := &nestedGitStub{
		topErr:    app.ErrNotRepository,
		checkouts: []string{"svc-a"},
		remotes:   map[string][]string{"/workspace/svc-a": {"https://github.com/acme/svc-a.git"}},
	}
	host := &fullBoardHostStub{
		boardHostStub: boardHostStub{
			detail: func() (GitBoardDetail, error) { return GitBoardDetail{}, errors.New("host boom") },
		},
	}
	board := NewGitBoard(ngit, host)
	// Repositories in non-git dir returns nested checkouts.
	if res, err := board.Repositories(ctx, "/workspace"); err != nil || res.GitRoot || len(res.Repositories) != 1 {
		t.Fatalf("Repositories nested = %+v, %v", res, err)
	}
	// Exact number lookup propagates host detail error.
	repo := HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "svc-a"}
	if _, err := board.List(ctx, "/workspace", GitBoardQuery{Kind: GitBoardIssues, State: "open", Page: 1, Repository: repo, Search: "#12"}); err == nil {
		t.Fatal("expected host error from exact lookup")
	}
	// Unknown checkout rejected.
	if _, err := board.Detail(ctx, "/workspace", HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "missing"}, GitBoardIssues, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Detail unknown checkout = %v", err)
	}
	// Checkout on gitRoot rejected.
	gitRootBoard := NewGitBoard(&pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/svc-a.git"}}, host)
	if _, err := gitRootBoard.Detail(ctx, "/repo", HostedRepository{Host: "github.com", Repository: "acme/svc-a", Checkout: "sub"}, GitBoardIssues, 1); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("Detail checkout on gitRoot = %v", err)
	}
}

type errBoardPubJournal struct{ err error }

func (j errBoardPubJournal) Load(context.Context, string, string) (*PullRequestPublicationRecord, error) {
	return nil, j.err
}
func (j errBoardPubJournal) Reserve(context.Context, string, string, string) (bool, error) {
	return false, j.err
}
func (j errBoardPubJournal) Finish(context.Context, string, string, PullRequestPublicationReceipt) error {
	return j.err
}

func TestGitHostJournalErrorAndRemoteParsing(t *testing.T) {
	ctx := context.Background()
	board := NewGitBoard(&pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/repo.git"}}, &fullBoardHostStub{})
	board.WithDiscussions(&fullBoardHostStub{}, errBoardPubJournal{err: errors.New("db down")}, NewPullRequestActivity(nil, nil))
	repo := HostedRepository{Host: "github.com", Repository: "acme/repo"}
	key := strings.Repeat("a", 32)
	if _, err := board.DiscussionStatus(ctx, "/repo", repo, GitBoardPullRequests, 1, key); err == nil {
		t.Fatal("expected journal load error")
	}
	if _, err := board.PublishDiscussion(ctx, "/repo", repo, GitBoardPullRequests, 1, GitBoardDiscussionInput{
		Key: key, Action: PullRequestComment, Body: "hi",
	}); err == nil {
		t.Fatal("expected journal error on publish")
	}
	// Checkout without WithCheckout fails cleanly.
	if _, err := board.Checkout(ctx, "/repo", PullRequestCheckoutInput{Repository: repo, Number: 0}); err == nil {
		t.Fatal("expected checkout error")
	}
	if _, err := board.Checkout(ctx, "/repo", PullRequestCheckoutInput{Repository: repo, Number: 1}); err == nil {
		t.Fatal("expected checkout unavailable error")
	}
	if _, err := board.ChangeLabels(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardSelectionChange{Add: []string{"bad\nlabel"}}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangeLabels bad label = %v", err)
	}
	if _, err := board.ChangeLabels(ctx, "/repo", repo, GitBoardIssues, 0, GitBoardSelectionChange{Add: []string{"bug"}}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangeLabels num 0 = %v", err)
	}
	if _, err := board.ChangePeople(ctx, "/repo", repo, GitBoardPullRequests, 0, GitBoardAssignees, GitBoardSelectionChange{}); !errors.Is(err, ErrInvalidGitBoard) {
		t.Fatalf("ChangePeople num 0 = %v", err)
	}
}

type raceReserveJournal struct{}

func (j raceReserveJournal) Load(context.Context, string, string) (*PullRequestPublicationRecord, error) {
	return nil, nil
}
func (j raceReserveJournal) Reserve(context.Context, string, string, string) (bool, error) {
	return false, nil
}
func (j raceReserveJournal) Finish(context.Context, string, string, PullRequestPublicationReceipt) error {
	return nil
}

func TestGitHostReserveRaceBranch(t *testing.T) {
	ctx := context.Background()
	board := NewGitBoard(&pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/repo.git"}}, &fullBoardHostStub{})
	board.WithDiscussions(&fullBoardHostStub{}, raceReserveJournal{}, NewPullRequestActivity(nil, nil))
	repo := HostedRepository{Host: "github.com", Repository: "acme/repo"}
	if _, err := board.PublishDiscussion(ctx, "/repo", repo, GitBoardIssues, 1, GitBoardDiscussionInput{
		Key: strings.Repeat("a", 32), Action: PullRequestComment, Body: "hi",
	}); !errors.Is(err, ErrPullRequestPublicationConflict) {
		t.Fatalf("race reserve = %v", err)
	}
}
