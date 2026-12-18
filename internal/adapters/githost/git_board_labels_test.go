package githost

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitBoardLabelCatalogReadsEveryPageAndKeepsInheritedAndArchivedLabels(t *testing.T) {
	cli := CLI{read: func(_ context.Context, root, cli, host, endpoint string, _ ...string) (string, error) {
		path, raw, _ := strings.Cut(endpoint, "?")
		q, _ := url.ParseQuery(raw)
		if root != "/repo" || cli != "glab" || host != "gitlab.com" || path != "projects/acme%2Fteam%2Frepo/labels" || q.Get("include_ancestor_groups") != "true" {
			t.Fatalf("unexpected catalog request %s %s %s %s", root, cli, host, endpoint)
		}
		switch q.Get("page") {
		case "1":
			entries := make([]map[string]any, 100)
			for i := range entries {
				entries[i] = map[string]any{"id": i + 1, "name": "Label", "color": "#ABCDEF"}
			}
			data, _ := json.Marshal(entries)
			return string(data), nil
		case "2":
			return `[{"id":101,"name":"team::review","color":"#123456","archived":true}]`, nil
		default:
			t.Fatalf("unexpected page %s", q.Get("page"))
			return "", nil
		}
	}}
	labels, err := cli.ListGitBoardLabels(t.Context(), "/repo", appgithost.HostedRepository{Host: "gitlab.com", Repository: "acme/team/repo"})
	index := slices.IndexFunc(labels, func(l appgithost.GitBoardLabel) bool { return l.Name == "team::review" })
	if err != nil || index < 0 || labels[index].Color != "#123456" || !labels[index].Archived {
		t.Fatalf("catalog has %d labels, inherited index %d, error %v", len(labels), index, err)
	}
}

func TestGitBoardLabelMutationUsesDeltasForEachHostAndConfirmsResult(t *testing.T) {
	for _, tc := range []struct {
		name, host, endpoint, catalog, operation, node string
		kind                                           appgithost.GitBoardKind
	}{
		{"GitHub PR", "github.com", "repos/acme/repo/pulls/17", "repos/acme/repo/labels", "addLabelsToLabelable", "PR_node", appgithost.GitBoardPullRequests},
		{"GitLab issue", "gitlab.com", "projects/acme%2Frepo/issues/17", "projects/acme%2Frepo/labels", "updateIssue", "", appgithost.GitBoardIssues},
		{"GitLab MR", "gitlab.com", "projects/acme%2Frepo/merge_requests/17", "projects/acme%2Frepo/labels", "mergeRequestSetLabels", "", appgithost.GitBoardPullRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			cli := CLI{
				read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
					path, _, _ := strings.Cut(endpoint, "?")
					switch path {
					case tc.catalog:
						return `[{"id":1,"node_id":"L_one","name":"bug"},{"id":2,"node_id":"L_two","name":"team::review"}]`, nil
					case tc.endpoint:
						if writes > 0 {
							return `{"number":17,"iid":17,"labels":["team::review","concurrent"]}`, nil
						}
						return `{"number":17,"iid":17,"node_id":"` + tc.node + `","labels":["bug","concurrent"]}`, nil
					}
					return "", errors.New("unexpected read")
				},
				write: func(_ context.Context, _, _, _, endpoint string, raw []byte) (int, string, error) {
					writes++
					var payload struct {
						Query     string
						Variables map[string]any
					}
					if err := json.Unmarshal(raw, &payload); err != nil || endpoint != "graphql" || !strings.Contains(payload.Query, tc.operation) {
						t.Fatalf("unexpected mutation %s %s", endpoint, raw)
					}
					if tc.host == "github.com" && (!strings.Contains(payload.Query, "removeLabelsFromLabelable") || !strings.Contains(string(raw), "L_one") || !strings.Contains(string(raw), "L_two")) {
						t.Fatalf("missing GitHub deltas %s", raw)
					}
					if tc.kind == appgithost.GitBoardIssues && (!strings.Contains(string(raw), "addLabelIds") || !strings.Contains(string(raw), "removeLabelIds")) {
						t.Fatalf("missing GitLab issue deltas %s", raw)
					}
					if tc.host == "gitlab.com" && tc.kind == appgithost.GitBoardPullRequests && (!strings.Contains(string(raw), "APPEND") || !strings.Contains(string(raw), "REMOVE")) {
						t.Fatalf("missing GitLab MR deltas %s", raw)
					}
					return 200, `{"data":{}}`, nil
				},
			}
			repo := appgithost.HostedRepository{Host: tc.host, Repository: "acme/repo", URL: "https://" + tc.host + "/acme/repo"}
			result, err := cli.ChangeGitBoardLabels(t.Context(), "/repo", repo, tc.kind, 17,
				appgithost.GitBoardSelectionChange{Add: []string{"team::review"}, Remove: []string{"bug"}})
			if err != nil || writes != 1 || result.Warning != "" || !slices.Equal(result.Item.Labels, []string{"team::review", "concurrent"}) {
				t.Fatalf("label result %+v, %v, %d writes", result, err, writes)
			}
		})
	}
}

func TestGitBoardLabelMutationRefusesToCreateOrAddArchivedLabels(t *testing.T) {
	cli := CLI{
		read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
			path, _, _ := strings.Cut(endpoint, "?")
			switch path {
			case "projects/acme%2Frepo/issues/17":
				return `{"iid":17,"labels":["bug"]}`, nil
			case "projects/acme%2Frepo/labels":
				return `[{"id":1,"name":"bug"},{"id":2,"name":"old","archived":true}]`, nil
			default:
				t.Fatalf("unexpected read %s", endpoint)
				return "", nil
			}
		},
		write: func(context.Context, string, string, string, string, []byte) (int, string, error) {
			t.Fatal("unexpected mutation for missing or archived label")
			return 0, "", nil
		},
	}
	repo := appgithost.HostedRepository{Host: "gitlab.com", Repository: "acme/repo"}
	for _, name := range []string{"new label", "old"} {
		_, err := cli.ChangeGitBoardLabels(t.Context(), "/repo", repo, appgithost.GitBoardIssues, 17,
			appgithost.GitBoardSelectionChange{Add: []string{name}, Remove: []string{"bug"}})
		if !errors.Is(err, appgithost.ErrInvalidGitBoard) {
			t.Fatalf("adding %q returned %v", name, err)
		}
	}
}
