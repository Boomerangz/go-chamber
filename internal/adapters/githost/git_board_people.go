package githost

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func actorHandle(actor activityActor) string { return cmp.Or(actor.Login, actor.Username) }

func (c CLI) boardPeopleTarget(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	role appgithost.GitBoardPeopleRole,
) (appgithost.GitBoardItem, string, string, error) {
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" || !role.Fits(kind) || number < 1 {
		return appgithost.GitBoardItem{}, "", "", appgithost.ErrInvalidGitBoard
	}
	current, err := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardItem{}, "", "", err
	}
	item := current.item(repo, kind)
	if role == appgithost.GitBoardReviewers && item.State != "open" {
		return appgithost.GitBoardItem{}, "", "", appgithost.ErrGitBoardChanged
	}
	permissions := c.boardPermissions(ctx, dir, repo, kind, number)
	if (role == appgithost.GitBoardAssignees && !permissions.Assignees) || (role == appgithost.GitBoardReviewers && !permissions.Reviewers) {
		return appgithost.GitBoardItem{}, "", "", appgithost.ErrGitBoardDenied
	}
	return item, cli, endpoint, nil
}

func (c CLI) ListGitBoardPeople(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	role appgithost.GitBoardPeopleRole,
) ([]appgithost.GitBoardPerson, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	item, cli, _, err := c.boardPeopleTarget(ctx, dir, repo, kind, number, role)
	if err != nil {
		return nil, err
	}
	return c.boardPeopleCatalog(ctx, dir, repo, cli, role, item.Author)
}

func (c CLI) boardPeopleCatalog(ctx context.Context, dir string, repo appgithost.HostedRepository, cli string, role appgithost.GitBoardPeopleRole,
	author string,
) ([]appgithost.GitBoardPerson, error) {
	endpoint := "repos/" + repo.Repository + "/assignees"
	read := c.activityReader(dir, cli, repo.Host)
	if cli == "glab" {
		return readBoardPeople(ctx, read, "projects/"+url.PathEscape(repo.Repository)+"/users", "")
	}
	if role == appgithost.GitBoardReviewers {
		people, err := readBoardPeople(ctx, read, "repos/"+repo.Repository+"/collaborators", author)
		if err == nil || ctx.Err() != nil {
			return people, err
		}
		// Triage accounts may request reviews while the collaborators endpoint requires push access.
		return readBoardPeople(ctx, read, endpoint, author)
	}
	return readBoardPeople(ctx, read, endpoint, "")
}

func readBoardPeople(ctx context.Context, read activityReader, endpoint, excluded string) ([]appgithost.GitBoardPerson, error) {
	const pageSize = 100
	params := url.Values{"per_page": {strconv.Itoa(pageSize)}}
	people := make([]appgithost.GitBoardPerson, 0)
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		params.Set("page", strconv.Itoa(page))
		var entries []struct {
			activityActor
			State string `json:"state"`
		}
		if err := read(ctx, endpoint+"?"+params.Encode(), &entries); err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name := actorHandle(entry.activityActor)
			key := strings.ToLower(name)
			if name == "" || seen[key] || strings.EqualFold(name, excluded) || (entry.State != "" && entry.State != "active") {
				continue
			}
			seen[key] = true
			people = append(people, appgithost.GitBoardPerson{Username: name, Name: entry.Name})
		}
		if len(entries) < pageSize {
			slices.SortFunc(people, func(a, b appgithost.GitBoardPerson) int {
				return cmp.Compare(strings.ToLower(a.Username), strings.ToLower(b.Username))
			})
			return people, nil
		}
	}
}

func (c CLI) ChangeGitBoardPeople(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	role appgithost.GitBoardPeopleRole, change appgithost.GitBoardSelectionChange,
) (appgithost.GitBoardSelectionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	item, cli, endpoint, err := c.boardPeopleTarget(ctx, dir, repo, kind, number, role)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, err
	}
	change = remainingBoardPeople(item, role, change)
	if len(change.Add)+len(change.Remove) == 0 {
		return appgithost.GitBoardSelectionResult{Item: item}, nil
	}
	if len(change.Add) > 0 {
		people, err := c.boardPeopleCatalog(ctx, dir, repo, cli, role, item.Author)
		if err != nil {
			return appgithost.GitBoardSelectionResult{}, err
		}
		for i, name := range change.Add {
			match := slices.IndexFunc(people, func(person appgithost.GitBoardPerson) bool { return strings.EqualFold(person.Username, name) })
			if match < 0 {
				return appgithost.GitBoardSelectionResult{}, fmt.Errorf("%w: %q is unavailable for this item. Reopen the picker to refresh the list", appgithost.ErrInvalidGitBoard, name)
			}
			change.Add[i] = people[match].Username
		}
	}
	if cli == "gh" {
		c.changeGitHubBoardPeople(ctx, dir, repo, endpoint, role, change)
	} else {
		mutation := gitLabBoardPeopleMutation(repo.Repository, number, role, change)
		_, _, _ = c.postReview(ctx, dir, cli, repo.Host)("graphql", mutation)
	}
	// A rejected operation or lost response can leave part of the selection applied.
	saved, err := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, fmt.Errorf("%w: people changes could not be confirmed. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
	}
	result := appgithost.GitBoardSelectionResult{Item: saved.item(repo, kind)}
	result.Remaining = remainingBoardPeople(result.Item, role, change)
	if len(result.Remaining.Add)+len(result.Remaining.Remove) > 0 {
		result.Warning = "The host did not apply every change. Review the remaining selection before retrying."
	}
	return result, nil
}

func remainingBoardPeople(item appgithost.GitBoardItem, role appgithost.GitBoardPeopleRole, change appgithost.GitBoardSelectionChange) appgithost.GitBoardSelectionChange {
	current := item.Assignees
	if role == appgithost.GitBoardReviewers {
		current = item.Reviewers
	}
	contains := func(name string) bool {
		return slices.ContainsFunc(current, func(username string) bool { return strings.EqualFold(username, name) })
	}
	return appgithost.GitBoardSelectionChange{
		Add:    slices.DeleteFunc(slices.Clone(change.Add), contains),
		Remove: slices.DeleteFunc(slices.Clone(change.Remove), func(name string) bool { return !contains(name) }),
	}
}

func (c CLI) changeGitHubBoardPeople(ctx context.Context, dir string, repo appgithost.HostedRepository, endpoint string, role appgithost.GitBoardPeopleRole,
	change appgithost.GitBoardSelectionChange,
) {
	resource := string(role)
	if role == appgithost.GitBoardReviewers {
		resource = "requested_reviewers"
	}
	send := c.activityWrite
	if send == nil {
		send = sendAPI
	}
	for _, op := range []struct {
		method string
		names  []string
	}{{http.MethodDelete, change.Remove}, {http.MethodPost, change.Add}} {
		if len(op.names) == 0 {
			continue
		}
		body, _ := json.Marshal(map[string][]string{string(role): op.names})
		_, _, _ = send(ctx, dir, "gh", repo.Host, op.method, endpoint+"/"+resource, body)
	}
}

func gitLabBoardPeopleMutation(repository string, number int64, role appgithost.GitBoardPeopleRole, change appgithost.GitBoardSelectionChange) map[string]any {
	field, inputType, usernames := "issueSetAssignees", "IssueSetAssigneesInput", "assigneeUsernames"
	if role == appgithost.GitBoardReviewers {
		field, inputType, usernames = "mergeRequestSetReviewers", "MergeRequestSetReviewersInput", "reviewerUsernames"
	}
	var declarations, fields []string
	variables := make(map[string]any)
	for _, op := range []struct {
		name, mode string
		names      []string
	}{{"remove", "REMOVE", change.Remove}, {"add", "APPEND", change.Add}} {
		if len(op.names) == 0 {
			continue
		}
		declarations = append(declarations, "$"+op.name+": "+inputType+"!")
		fields = append(fields, op.name+": "+field+"(input: $"+op.name+") { errors }")
		variables[op.name] = map[string]any{"projectPath": repository, "iid": strconv.FormatInt(number, 10), "operationMode": op.mode, usernames: op.names}
	}
	return map[string]any{"query": "mutation BoardPeople(" + strings.Join(declarations, ", ") + ") { " + strings.Join(fields, " ") + " }", "variables": variables}
}
