package githost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubMergeWatchReadsTheWatchedPullRequestAfterCheckoutRemoval(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name, dir, expectedDir string
		status                 int
		body                   string
		state                  string
		pending                bool
	}{
		{"queued", root, root, http.StatusOK, `{"number":17,"state":"OPEN","isInMergeQueue":true}`, "open", true},
		{"merged after removal", filepath.Join(root, "removed"), "", http.StatusOK, `{"number":17,"state":"MERGED"}`, "merged", false},
		{"auto merge enabled", root, root, http.StatusOK, `{"number":17,"state":"OPEN","autoMergeRequest":{"enabledAt":"2026-02-02T00:00:00Z"}}`, "open", true},
		{"different pull request", root, root, http.StatusOK, `{"number":18,"state":"MERGED"}`, "", false},
		{"host unavailable", root, root, http.StatusServiceUnavailable, `null`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{write: func(ctx context.Context, dir, binary, host, endpoint string, payload []byte) (int, string, error) {
				t.Helper()
				var request struct {
					Query     string
					Variables struct {
						Owner, Name string
						Number      int
					}
				}
				if err := json.Unmarshal(payload, &request); err != nil {
					t.Fatal(err)
				}
				if dir != tc.expectedDir || binary != "gh" || host != "github.com" || endpoint != "graphql" ||
					request.Variables.Owner != "acme" || request.Variables.Name != "service" || request.Variables.Number != 17 ||
					!strings.Contains(request.Query, "isInMergeQueue") {
					t.Fatalf("unexpected merge watch request: %s %s %s %s %+v", dir, binary, host, endpoint, request)
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("request has no deadline")
				}
				return tc.status, `{"data":{"repository":{"pullRequest":` + tc.body + `}}}`, nil
			}}
			status, err := cli.ReadGitBoardMergeWatch(t.Context(), appgithost.GitBoardMergeWatch{Directory: tc.dir, Repository: "acme/service", Number: 17})
			if tc.state == "" {
				if !errors.Is(err, app.ErrPullRequestUnavailable) || status != (appgithost.GitBoardMergeWatchStatus{}) {
					t.Fatalf("unsafe merge watch status %+v, error %v", status, err)
				}
				return
			}
			if err != nil || status.State != tc.state || status.Pending != tc.pending {
				t.Fatalf("merge watch %+v, error %v", status, err)
			}
		})
	}
}
