package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

const boardPageSize = 30

type boardLabel string

func (label *boardLabel) UnmarshalJSON(raw []byte) error {
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		var record struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			return err
		}
		name = record.Name
	}
	*label = boardLabel(name)
	return nil
}

type hostBoardItem struct {
	Number      int64  `json:"number"`
	NodeID      string `json:"node_id"`
	IID         int64  `json:"iid"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Description string `json:"description"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	LockVersion *int   `json:"lock_version"`
	Repository  string `json:"repository_url"`
	User        struct {
		activityActor
		CanMerge bool `json:"can_merge"`
	} `json:"user"`
	Author           activityActor   `json:"author"`
	Labels           []boardLabel    `json:"labels"`
	Assignees        []activityActor `json:"assignees"`
	Reviewers        []activityActor `json:"reviewers"`
	Requested        []activityActor `json:"requested_reviewers"`
	Updated          time.Time       `json:"updated_at"`
	Merged           *time.Time      `json:"merged_at"`
	Draft            bool            `json:"draft"`
	WorkInProgress   bool            `json:"work_in_progress"`
	RebaseInProgress bool            `json:"rebase_in_progress"`
	TargetBranch     string          `json:"target_branch"`
	SourceBranch     string          `json:"source_branch"`
	SHA              string          `json:"sha"`
	DiffRefs         struct {
		Head string `json:"head_sha"`
	} `json:"diff_refs"`
	HeadPipeline *gitLabBoardPipeline `json:"head_pipeline"`
	Base, Head   struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	PullRequest *struct {
		Merged *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

func (i hostBoardItem) item(repo appgithost.HostedRepository, kind appgithost.GitBoardKind) appgithost.GitBoardItem {
	item := appgithost.GitBoardItem{Kind: kind, Number: i.Number, Title: i.Title, Body: i.Body, State: i.State, StateReason: i.StateReason, Updated: i.Updated,
		Author: i.User.display(), BaseBranch: i.Base.Ref, HeadBranch: i.Head.Ref, Head: i.Head.SHA,
		Draft: kind == appgithost.GitBoardPullRequests && (i.Draft || i.WorkInProgress)}
	if repo.Host == "gitlab.com" {
		item.Number, item.Body, item.Author = i.IID, i.Description, i.Author.display()
		item.BaseBranch, item.HeadBranch = i.TargetBranch, i.SourceBranch
		item.Head = i.SHA
		if item.Head == "" {
			item.Head = i.DiffRefs.Head
		}
	}
	if !isCommit(item.Head) {
		item.Head = ""
	} else {
		item.Head = strings.ToLower(item.Head)
	}
	if item.State == "opened" {
		item.State = "open"
	}
	if i.Merged != nil || (i.PullRequest != nil && i.PullRequest.Merged != nil) {
		item.State = "merged"
	}
	item.URL = appgithost.GitBoardItemURL(repo, kind, item.Number)
	for _, label := range i.Labels {
		item.Labels = append(item.Labels, string(label))
	}
	for _, actor := range i.Assignees {
		if handle := actorHandle(actor); handle != "" {
			item.Assignees = append(item.Assignees, handle)
		}
	}
	reviewers := i.Requested
	if repo.Host == "gitlab.com" {
		reviewers = i.Reviewers
	}
	for _, actor := range reviewers {
		if handle := actorHandle(actor); handle != "" {
			item.Reviewers = append(item.Reviewers, handle)
		}
	}
	return item
}

func (c CLI) ListGitBoardItems(ctx context.Context, dir string, q appgithost.GitBoardQuery) (appgithost.GitBoardPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	switch q.Repository.Host {
	case "github.com":
		return githubBoardList(ctx, c.activityReader(dir, "gh", q.Repository.Host), q)
	case "gitlab.com":
		return gitlabBoardList(ctx, c.activityReader(dir, "glab", q.Repository.Host), q)
	default:
		return appgithost.GitBoardPage{}, appgithost.ErrInvalidGitBoard
	}
}

func githubBoardList(ctx context.Context, read activityReader, q appgithost.GitBoardQuery) (appgithost.GitBoardPage, error) {
	return githubBoardSearch(ctx, read, q, []appgithost.HostedRepository{q.Repository})
}

func githubBoardSearch(ctx context.Context, read activityReader, q appgithost.GitBoardQuery, repositories []appgithost.HostedRepository) (appgithost.GitBoardPage, error) {
	search, err := parseGitHubBoardSearch(q.Search)
	if err != nil {
		return appgithost.GitBoardPage{}, err
	}
	repositories, err = search.repositories(repositories)
	if err != nil {
		return appgithost.GitBoardPage{}, err
	}
	if len(repositories) == 0 {
		return appgithost.GitBoardPage{Items: []appgithost.GitBoardItem{}}, nil
	}
	byURL := make(map[string]appgithost.HostedRepository, len(repositories))
	for _, repo := range repositories {
		byURL["https://api.github.com/repos/"+strings.ToLower(repo.Repository)] = repo
	}
	params := boardPageParams(q.Page)
	params.Set("q", search.query(q, repositories))
	if search.sort != "" {
		params.Set("sort", search.sort)
		params.Set("order", search.order)
	}
	var response struct {
		Items      []hostBoardItem `json:"items"`
		Total      int             `json:"total_count"`
		Incomplete bool            `json:"incomplete_results"`
	}
	if err := read(ctx, "search/issues?"+params.Encode(), &response); err != nil {
		return appgithost.GitBoardPage{}, err
	}
	result := appgithost.GitBoardPage{Items: make([]appgithost.GitBoardItem, 0, len(response.Items)), Incomplete: response.Incomplete || response.Total > 1000,
		More: q.Page*boardPageSize < min(response.Total, 1000)}
	for _, entry := range response.Items {
		repo, allowed := byURL[strings.ToLower(entry.Repository)]
		if entry.Number < 1 || !allowed ||
			(entry.PullRequest != nil) != (q.Kind == appgithost.GitBoardPullRequests) {
			continue
		}
		item := entry.item(repo, q.Kind)
		if q.All {
			item.Repository = &repo
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func gitlabBoardList(ctx context.Context, read activityReader, q appgithost.GitBoardQuery) (appgithost.GitBoardPage, error) {
	params := boardPageParams(q.Page)
	params.Set("scope", "all")
	params.Set("order_by", "updated_at")
	params.Set("sort", "desc")
	switch q.State {
	case "open":
		params.Set("state", "opened")
	case "all":
	default:
		params.Set("state", q.State)
	}
	if q.Search != "" {
		params.Set("search", q.Search)
		params.Set("in", "title")
	}
	if len(q.Labels) > 0 {
		params.Set("labels", strings.Join(q.Labels, ","))
	}
	people := map[string]string{"assigned": "assignee_username", "created": "author_username", "review": "reviewer_username"}
	if filter := people[q.People]; filter != "" {
		var viewer activityActor
		if err := read(ctx, "user", &viewer); err != nil {
			return appgithost.GitBoardPage{}, err
		}
		if viewer.Username == "" {
			return appgithost.GitBoardPage{}, fmt.Errorf("%w: sign in to GitLab to filter by your account", app.ErrPullRequestUnavailable)
		}
		params.Set(filter, viewer.Username)
	}
	var entries []hostBoardItem
	if err := read(ctx, gitlabBoardPath(q.Repository, q.Kind)+"?"+params.Encode(), &entries); err != nil {
		return appgithost.GitBoardPage{}, err
	}
	result := appgithost.GitBoardPage{Items: make([]appgithost.GitBoardItem, 0, len(entries)), More: len(entries) == boardPageSize}
	for _, entry := range entries {
		if entry.IID > 0 {
			result.Items = append(result.Items, entry.item(q.Repository, q.Kind))
		}
	}
	return result, nil
}

func gitlabBoardPath(repo appgithost.HostedRepository, kind appgithost.GitBoardKind) string {
	resource := "/issues"
	if kind == appgithost.GitBoardPullRequests {
		resource = "/merge_requests"
	}
	return "projects/" + url.PathEscape(repo.Repository) + resource
}

func boardPageParams(page int) url.Values {
	return url.Values{"per_page": {strconv.Itoa(boardPageSize)}, "page": {strconv.Itoa(page)}}
}

func boardItemEndpoint(repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) (cli, endpoint string) {
	suffix := "/" + strconv.FormatInt(number, 10)
	switch repo.Host {
	case "github.com":
		resource := "/issues"
		if kind == appgithost.GitBoardPullRequests {
			resource = "/pulls"
		}
		return "gh", "repos/" + repo.Repository + resource + suffix
	case "gitlab.com":
		return "glab", gitlabBoardPath(repo, kind) + suffix
	default:
		return "", ""
	}
}

func readBoardRecord(ctx context.Context, read activityReader, cli, endpoint string, kind appgithost.GitBoardKind, number int64) (hostBoardItem, error) {
	var record hostBoardItem
	if err := read(ctx, endpoint, &record); err != nil {
		return record, err
	}
	if (cli == "gh" && (record.Number != number || (kind == appgithost.GitBoardIssues && record.PullRequest != nil))) ||
		(cli == "glab" && record.IID != number) {
		return record, appgithost.ErrInvalidGitBoard
	}
	return record, nil
}

func (c CLI) ReadGitBoardReference(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) (appgithost.GitBoardItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.GitBoardItem{}, appgithost.ErrInvalidGitBoard
	}
	record, err := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardItem{}, err
	}
	return record.item(repo, kind), nil
}

func (c CLI) ReadGitBoardItem(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) (appgithost.GitBoardDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.GitBoardDetail{}, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	record, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardDetail{}, err
	}
	item := record.item(repo, kind)
	result := appgithost.GitBoardDetail{Item: item}
	var lookups sync.WaitGroup
	lookups.Go(func() {
		permissions, merge := c.boardAccess(ctx, dir, repo, kind, number)
		result.Permissions = permissions
		if merge.matches(item) {
			result.Item.MergeState = merge.state
		}
		if kind == appgithost.GitBoardPullRequests && item.State == "open" && item.Head != "" && item.BaseBranch != "" && !item.Draft {
			if cli == "glab" && record.User.CanMerge {
				merge.methods = []string{"project"}
			}
			if merge.state == nil || merge.matches(item) {
				result.MergeMethods = merge.methods
			}
		}
	})
	if kind == appgithost.GitBoardPullRequests {
		lookups.Go(func() { result.Checks = c.boardChecks(ctx, dir, repo, item, record.HeadPipeline) })
	}
	lookups.Wait()
	if result.Permissions.Edit {
		result.EditRevision = item.TextRevision()
	}
	return result, nil
}
