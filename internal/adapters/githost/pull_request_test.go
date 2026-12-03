package githost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestGitHubDoesNotReturnADiffWhenRevisionsChangeDuringTheFetch(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	metadataReads, diffReads := 0, 0
	client := CLI{read: func(_ context.Context, dir, cli, host, endpoint string, args ...string) (string, error) {
		if dir != "/src" || cli != "gh" || host != "github.com" || endpoint != "repos/group/repo/pulls/17" {
			t.Fatalf("unexpected source %q %s %s %s", dir, cli, host, endpoint)
		}
		if slices.Contains(args, "Accept: application/vnd.github.diff") {
			diffReads++
			return "host response", nil
		}
		metadataReads++
		if metadataReads == 2 {
			head = strings.Repeat("c", 40)
		}
		return fmt.Sprintf(`{"title":"Check revision","changed_files":1,"base":{"sha":%q},"head":{"sha":%q}}`, base, head), nil
	}}
	ref := app.PullRequestRef{Host: "github.com", Repository: "group/repo", Number: 17}
	if _, patch, err := client.ReadPullRequest(context.Background(), "/src", ref); !errors.Is(err, app.ErrPullRequestChanged) || patch != "" || metadataReads != 2 || diffReads != 1 {
		t.Fatalf("changed repository returned patch %q, err %v, %d metadata requests and %d diff requests", patch, err, metadataReads, diffReads)
	}
}

func TestGitLabRejectsIncompleteHostedDiffsBeforeDownloadingThePatch(t *testing.T) {
	for _, listing := range []string{`[]`, `[{"collapsed":true}]`, `[{"too_large":true}]`} {
		t.Run(listing, func(t *testing.T) {
			const endpoint = "projects/group%2Fsub%2Frepo/merge_requests/17"
			client := CLI{read: func(_ context.Context, _, cli, host, requested string, _ ...string) (string, error) {
				if cli != "glab" || host != "gitlab.com" {
					t.Fatalf("unexpected client %s %s", cli, host)
				}
				switch requested {
				case endpoint:
					return fmt.Sprintf(`{"changes_count":"1","diff_refs":{"base_sha":%q,"head_sha":%q}}`, strings.Repeat("a", 40), strings.Repeat("b", 40)), nil
				case endpoint + "/diffs?per_page=65":
					return listing, nil
				default:
					t.Fatalf("unexpected patch request %q", requested)
					return "", nil
				}
			}}
			ref := app.PullRequestRef{Host: "gitlab.com", Repository: "group/sub/repo", Number: 17}
			if _, patch, err := client.ReadPullRequest(context.Background(), "/src", ref); !errors.Is(err, app.ErrPullRequestUnavailable) || patch != "" {
				t.Fatalf("partial listing returned patch %q, error %v", patch, err)
			}
		})
	}
}
