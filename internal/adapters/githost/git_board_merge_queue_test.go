package githost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestBoardGitHubQueueAndAutoMergeUseTheConfirmedPullRequest(t *testing.T) {
	head := strings.Repeat("a", 40)
	const enabledAt = "2026-12-03T10:00:00Z"
	for _, tc := range []struct {
		name, action, method, entry, confirmedEntry, auto, confirmedAuto, mutation string
		queue, stale, lost                                                         bool
		input                                                                      map[string]string
		wantEntry, wantAuto                                                        string
		want                                                                       error
	}{
		{name: "enqueue", action: "merge", method: "queue", queue: true, mutation: "enqueuePullRequest",
			input: map[string]string{"pullRequestId": "PR_17", "expectedHeadOid": head}, wantEntry: "QE_1"},
		{name: "already enqueued", action: "merge", method: "queue", queue: true, entry: "QE_1", wantEntry: "QE_1"},
		{name: "enqueue timeout reconciled", action: "merge", method: "queue", queue: true, mutation: "enqueuePullRequest", lost: true,
			input: map[string]string{"pullRequestId": "PR_17", "expectedHeadOid": head}, wantEntry: "QE_1"},
		{name: "changed target since REST read", action: "merge", method: "queue", queue: true, stale: true, want: appgithost.ErrGitBoardChanged},
		{name: "direct method when queue required", action: "merge", method: "squash", queue: true, want: appgithost.ErrGitBoardMergeBlocked},
		{name: "dequeue", action: "dequeue", queue: true, entry: "QE_1", confirmedEntry: "QE_1", mutation: "dequeuePullRequest",
			input: map[string]string{"id": "PR_17"}},
		{name: "different queue entry", action: "dequeue", queue: true, entry: "QE_2", confirmedEntry: "QE_1", want: appgithost.ErrGitBoardChanged},
		{name: "wait for checks", action: "auto-merge", method: "squash", mutation: "enablePullRequestAutoMerge",
			input: map[string]string{"pullRequestId": "PR_17", "expectedHeadOid": head, "mergeMethod": "SQUASH"}, wantAuto: enabledAt},
		{name: "failed auto-merge response reconciles the actual state", action: "auto-merge", method: "squash", mutation: "enablePullRequestAutoMerge", lost: true,
			input: map[string]string{"pullRequestId": "PR_17", "expectedHeadOid": head, "mergeMethod": "SQUASH"}, wantAuto: enabledAt},
		{name: "wait for the queue", action: "auto-merge", method: "queue", queue: true, mutation: "enablePullRequestAutoMerge",
			input: map[string]string{"pullRequestId": "PR_17", "expectedHeadOid": head}, wantAuto: enabledAt},
		{name: "cancel auto-merge", action: "cancel-auto-merge", auto: enabledAt, confirmedAuto: enabledAt, mutation: "disablePullRequestAutoMerge",
			input: map[string]string{"pullRequestId": "PR_17"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service"}
			entry, auto, writes := tc.entry, tc.auto, 0
			branch := "main"
			if tc.stale {
				branch = "other"
			}
			queueEntry := func(id string) string {
				if id == "" {
					return "null"
				}
				return fmt.Sprintf(`{"id":%q,"state":"AWAITING_CHECKS","position":3}`, id)
			}
			autoMerge := func() string {
				if auto == "" {
					return "null"
				}
				return fmt.Sprintf(`{"enabledAt":%q}`, auto)
			}
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					if path != "repos/acme/service/pulls/17" {
						t.Fatalf("REST resource %s", path)
					}
					return fmt.Sprintf(`{"number":17,"state":"open","node_id":"PR_17","head":{"sha":%q},"base":{"ref":"main"}}`, head), nil
				},
				write: func(_ context.Context, _, _, _, endpoint string, payload []byte) (int, string, error) {
					if endpoint != "graphql" {
						t.Fatalf("unexpected endpoint %s", endpoint)
					}
					if strings.Contains(string(payload), "query BoardPermissions") {
						return 200, fmt.Sprintf(`{"data":{"project":{"viewerPermission":"WRITE","squashMergeAllowed":true,"autoMergeAllowed":true,
							"item":{"headRefOid":%q,"baseRefName":%q,"state":"OPEN","isMergeQueueEnabled":%t,"isInMergeQueue":%t,"mergeQueueEntry":%s,"autoMergeRequest":%s}}}}`,
							head, branch, tc.queue, entry != "", queueEntry(entry), autoMerge()), nil
					}
					writes++
					if tc.mutation == "" || !strings.Contains(string(payload), tc.mutation+"(") {
						t.Fatalf("unexpected mutation %s", payload)
					}
					var wire struct {
						Variables struct{ Input map[string]string }
					}
					if err := json.Unmarshal(payload, &wire); err != nil || !reflect.DeepEqual(wire.Variables.Input, tc.input) {
						t.Fatalf("mutation payload %s, want %+v", payload, tc.input)
					}
					removedEntry := entry
					entry, auto = tc.wantEntry, tc.wantAuto
					if tc.lost {
						if tc.action == "auto-merge" {
							return 503, `{"data":{"result":{"pullRequest":{"id":"PR_17","state":"MERGED"}}}}`, errors.New("host response failed")
						}
						return 0, "", errors.New("connection lost")
					}
					switch tc.mutation {
					case "enqueuePullRequest":
						return 200, fmt.Sprintf(`{"data":{"result":{"mergeQueueEntry":%s}}}`, queueEntry(entry)), nil
					case "dequeuePullRequest":
						return 200, fmt.Sprintf(`{"data":{"result":{"mergeQueueEntry":%s}}}`, queueEntry(removedEntry)), nil
					default:
						return 200, fmt.Sprintf(`{"data":{"result":{"pullRequest":{"id":"PR_17","state":"OPEN","autoMergeRequest":%s,"isInMergeQueue":false}}}}`, autoMerge()), nil
					}
				},
				activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
					t.Fatal("queue actions must not use the direct merge endpoint")
					return 0, "", nil
				},
			}
			change := appgithost.GitBoardUpdate{Action: tc.action, Head: head, BaseBranch: "main", MergeMethod: tc.method,
				QueueEntry: tc.confirmedEntry, AutoMergeAt: tc.confirmedAuto}
			item, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17, change)
			if !errors.Is(err, tc.want) || (tc.mutation == "") != (writes == 0) {
				t.Fatalf("update %+v, %v, writes %d, want %v", item, err, writes, tc.want)
			}
			if err == nil && (item.State != "open" || item.MergeState == nil || item.MergeState.QueueEntry != tc.wantEntry || item.MergeState.AutoMergeAt != tc.wantAuto ||
				item.MergeState.Queued != (tc.wantEntry != "") || (tc.wantEntry != "" && item.MergeState.QueuePosition != 3)) {
				t.Fatalf("unexpected merge state %+v, item %+v", item.MergeState, item)
			}
		})
	}
}
