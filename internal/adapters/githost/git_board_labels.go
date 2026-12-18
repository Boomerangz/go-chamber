package githost

import (
	"cmp"
	"context"
	"encoding/hex"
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

type boardCatalogLabel struct {
	appgithost.GitBoardLabel
	ID         int64  `json:"id"`
	NodeID     string `json:"node_id"`
	ArchivedAt string `json:"archived_at"`
}

func (c CLI) ListGitBoardLabels(ctx context.Context, dir string, repo appgithost.HostedRepository) ([]appgithost.GitBoardLabel, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	catalog, err := c.boardLabelCatalog(ctx, dir, repo)
	if err != nil {
		return nil, err
	}
	result := make([]appgithost.GitBoardLabel, 0, len(catalog))
	for _, entry := range catalog {
		result = append(result, entry.GitBoardLabel)
	}
	slices.SortFunc(result, func(a, b appgithost.GitBoardLabel) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return result, nil
}

func (c CLI) boardLabelCatalog(ctx context.Context, dir string, repo appgithost.HostedRepository) (map[string]boardCatalogLabel, error) {
	cli, endpoint := "gh", "repos/"+repo.Repository+"/labels"
	params := url.Values{"per_page": {"100"}}
	switch repo.Host {
	case "github.com":
	case "gitlab.com":
		cli, endpoint = "glab", "projects/"+url.PathEscape(repo.Repository)+"/labels"
		params.Set("include_ancestor_groups", "true")
	default:
		return nil, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	result := make(map[string]boardCatalogLabel)
	for page := 1; ; page++ {
		params.Set("page", strconv.Itoa(page))
		var entries []boardCatalogLabel
		if err := read(ctx, endpoint+"?"+params.Encode(), &entries); err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if strings.TrimSpace(entry.Name) == "" || (cli == "gh" && entry.NodeID == "") || (cli == "glab" && entry.ID <= 0) {
				continue
			}
			entry.Archived = entry.Archived || entry.ArchivedAt != ""
			rgb := strings.TrimPrefix(entry.Color, "#")
			if _, err := hex.DecodeString(rgb); len(rgb) == 6 && err == nil {
				entry.Color = "#" + rgb
			} else {
				entry.Color = ""
			}
			if previous, exists := result[entry.Name]; !exists || (previous.Archived && !entry.Archived) {
				result[entry.Name] = entry
			}
		}
		if len(entries) < 100 {
			return result, nil
		}
	}
}

// Only apply the requested changes. Reading the current item also makes retries safe after a partial write.
func (c CLI) ChangeGitBoardLabels(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	change appgithost.GitBoardSelectionChange,
) (appgithost.GitBoardSelectionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.GitBoardSelectionResult{}, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	current, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, err
	}
	item := current.item(repo, kind)
	change = remainingBoardLabels(item.Labels, change)
	if len(change.Add)+len(change.Remove) == 0 {
		return appgithost.GitBoardSelectionResult{Item: item}, nil
	}
	catalog, err := c.boardLabelCatalog(ctx, dir, repo)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, err
	}
	add, err := boardLabelIDs(cli, catalog, change.Add, true)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, err
	}
	remove, err := boardLabelIDs(cli, catalog, change.Remove, false)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, err
	}
	if cli == "gh" && current.NodeID == "" {
		return appgithost.GitBoardSelectionResult{}, app.ErrPullRequestUnavailable
	}
	mutation := boardLabelMutation(cli, repo.Repository, kind, number, current.NodeID, add, remove)
	status, _, _ := c.postReview(ctx, dir, cli, repo.Host)("graphql", mutation)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return appgithost.GitBoardSelectionResult{}, appgithost.ErrGitBoardDenied
	}
	// GraphQL may apply the first operation before rejecting the second, or lose the response entirely.
	// Read the actual labels before confirming success or returning the remainder for a retry.
	saved, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardSelectionResult{}, fmt.Errorf("%w: label changes could not be confirmed. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
	}
	result := appgithost.GitBoardSelectionResult{Item: saved.item(repo, kind)}
	result.Remaining = remainingBoardLabels(result.Item.Labels, change)
	if len(result.Remaining.Add)+len(result.Remaining.Remove) > 0 {
		result.Warning = "The host did not apply every label change. Review the remaining selection before retrying."
	}
	return result, nil
}

func remainingBoardLabels(labels []string, change appgithost.GitBoardSelectionChange) appgithost.GitBoardSelectionChange {
	return appgithost.GitBoardSelectionChange{
		Add:    slices.DeleteFunc(slices.Clone(change.Add), func(name string) bool { return slices.Contains(labels, name) }),
		Remove: slices.DeleteFunc(slices.Clone(change.Remove), func(name string) bool { return !slices.Contains(labels, name) }),
	}
}

func boardLabelIDs(cli string, catalog map[string]boardCatalogLabel, names []string, adding bool) ([]string, error) {
	ids := make([]string, 0, len(names))
	for _, name := range names {
		entry, exists := catalog[name]
		if !exists || (adding && entry.Archived) {
			return nil, fmt.Errorf("%w: label %q is no longer available. Reopen the label picker to refresh the catalog", appgithost.ErrInvalidGitBoard, name)
		}
		id := entry.NodeID
		if cli == "glab" {
			id = "gid://gitlab/Label/" + strconv.FormatInt(entry.ID, 10)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func boardLabelMutation(cli, repository string, kind appgithost.GitBoardKind, number int64, node string, add, remove []string) map[string]any {
	if cli == "glab" && kind == appgithost.GitBoardIssues {
		return map[string]any{
			"query": `mutation BoardLabels($input: UpdateIssueInput!) { updateIssue(input: $input) { errors } }`,
			"variables": map[string]any{"input": map[string]any{"projectPath": repository, "iid": strconv.FormatInt(number, 10),
				"addLabelIds": add, "removeLabelIds": remove}},
		}
	}
	var declarations, fields []string
	variables := make(map[string]any)
	for _, op := range []struct {
		name, githubMutation, githubType, gitlabMode string
		ids                                          []string
	}{
		{"add", "addLabelsToLabelable", "AddLabelsToLabelableInput", "APPEND", add},
		{"remove", "removeLabelsFromLabelable", "RemoveLabelsFromLabelableInput", "REMOVE", remove},
	} {
		if len(op.ids) == 0 {
			continue
		}
		if cli == "glab" {
			declarations = append(declarations, "$"+op.name+": MergeRequestSetLabelsInput!")
			fields = append(fields, op.name+": mergeRequestSetLabels(input: $"+op.name+") { errors }")
			variables[op.name] = map[string]any{"projectPath": repository, "iid": strconv.FormatInt(number, 10), "labelIds": op.ids, "operationMode": op.gitlabMode}
		} else {
			declarations = append(declarations, "$"+op.name+": "+op.githubType+"!")
			fields = append(fields, op.name+": "+op.githubMutation+"(input: $"+op.name+") { clientMutationId }")
			variables[op.name] = map[string]any{"labelableId": node, "labelIds": op.ids}
		}
	}
	return map[string]any{"query": "mutation BoardLabels(" + strings.Join(declarations, ", ") + ") { " + strings.Join(fields, " ") + " }", "variables": variables}
}
