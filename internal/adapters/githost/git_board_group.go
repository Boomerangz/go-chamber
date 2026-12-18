package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

type githubBoardGroupRepository struct {
	NameWithOwner string
	Item          struct {
		Number    int64
		Title     string
		State     string
		UpdatedAt time.Time
		Author    struct{ Login string }
	}
}

func (c CLI) ListGitBoardGroup(ctx context.Context, dir string, repositories []appgithost.HostedRepository, q appgithost.GitBoardQuery, number int64) (appgithost.GitBoardPage, error) {
	result := appgithost.GitBoardPage{Items: []appgithost.GitBoardItem{}, Exact: number > 0}
	if len(repositories) == 0 || number > math.MaxInt32 {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	request := githubBoardGroupQuery(repositories, q, number)
	// gh can exit nonzero after writing a usable partial GraphQL response.
	status, body, _ := c.postReview(ctx, dir, "gh", "github.com")("graphql", request)
	var response struct {
		Data map[string]githubBoardGroupRepository
	}
	if ctx.Err() != nil || status != http.StatusOK || json.Unmarshal([]byte(body), &response) != nil || len(response.Data) == 0 {
		return appgithost.GitBoardPage{}, fmt.Errorf("%w: could not read the project's GitHub repositories", app.ErrPullRequestUnavailable)
	}
	var readable []appgithost.HostedRepository
	for i, repo := range repositories {
		record := response.Data[fmt.Sprintf("r%d", i)]
		if !strings.EqualFold(record.NameWithOwner, repo.Repository) {
			result.Excluded = append(result.Excluded, appgithost.GitBoardExclusion{Repository: repo, Reason: appgithost.GitBoardUnavailableRepo})
			continue
		}
		if number == 0 {
			readable = append(readable, repo)
		} else if record.Item.Number == number {
			result.Items = append(result.Items, appgithost.GitBoardItem{
				Repository: &repo, Kind: q.Kind, Number: number, Title: record.Item.Title, State: strings.ToLower(record.Item.State),
				URL: appgithost.GitBoardItemURL(repo, q.Kind, number), Updated: record.Item.UpdatedAt, Author: record.Item.Author.Login,
			})
		}
	}
	if result.Exact {
		slices.SortStableFunc(result.Items, func(a, b appgithost.GitBoardItem) int { return b.Updated.Compare(a.Updated) })
	}
	if len(readable) == 0 {
		return result, nil
	}
	q.All = true
	page, err := githubBoardSearch(ctx, c.activityReader(dir, "gh", "github.com"), q, readable)
	page.Excluded = result.Excluded
	return page, err
}

func githubBoardGroupQuery(repositories []appgithost.HostedRepository, q appgithost.GitBoardQuery, number int64) map[string]any {
	var definitions []string
	var fields strings.Builder
	variables := make(map[string]any)
	item := ""
	if number > 0 {
		itemField := "issue"
		if q.Kind == appgithost.GitBoardPullRequests {
			itemField = "pullRequest"
		}
		item = " item: " + itemField + "(number: $number) { number title state updatedAt author { login } }"
		definitions = append(definitions, "$number: Int!")
		variables["number"] = number
	}
	for index, repo := range repositories {
		ownerKey, nameKey := fmt.Sprintf("owner%d", index), fmt.Sprintf("name%d", index)
		owner, name, _ := strings.Cut(repo.Repository, "/")
		variables[ownerKey], variables[nameKey] = owner, name
		definitions = append(definitions, "$"+ownerKey+": String!", "$"+nameKey+": String!")
		fmt.Fprintf(&fields, "r%d: repository(owner: $%s, name: $%s) { nameWithOwner", index, ownerKey, nameKey)
		if q.Repository.Repository == "" || q.Repository == repo {
			fields.WriteString(item)
		}
		fields.WriteString(" }\n")
	}
	return map[string]any{"query": "query BoardGroup(" + strings.Join(definitions, ", ") + ") {\n" + fields.String() + "}", "variables": variables}
}
