package githost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

type postReview func(string, any) (int, string, error)

func (c CLI) PublishPullRequest(ctx context.Context, dir string, subject app.PullRequestSubject, action appgithost.PullRequestPublicationAction, body string) appgithost.PullRequestPublicationReceipt {
	cli, endpoint := pullRequestEndpoint(subject.PullRequestRef)
	post := c.postReview(ctx, dir, cli, subject.Host)
	switch cli {
	case "gh":
		if action == appgithost.PullRequestComment {
			return publishHostNote(post, githubIssue(subject.PullRequestRef)+"/comments", subject.URL+"#issuecomment-", body)
		}
		return publishGitHubReview(post, endpoint, subject, action, body)
	case "glab":
		return publishGitLabReview(post, endpoint, subject, action, body)
	default:
		return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: "This Git host does not support review publication."}
	}
}

func (c CLI) postReview(ctx context.Context, dir, cli, host string) postReview {
	write := c.write
	if write == nil {
		write = writeAPI
	}
	return func(endpoint string, payload any) (int, string, error) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, "", err
		}
		return write(ctx, dir, cli, host, endpoint, raw)
	}
}

func publishGitHubReview(post postReview, endpoint string, subject app.PullRequestSubject, action appgithost.PullRequestPublicationAction, body string) appgithost.PullRequestPublicationReceipt {
	events := map[appgithost.PullRequestPublicationAction]string{
		appgithost.PullRequestApprove: "APPROVE", appgithost.PullRequestRequestChanges: "REQUEST_CHANGES",
	}
	status, raw, err := post(endpoint+"/reviews", map[string]string{"commit_id": subject.Head, "event": events[action], "body": body})
	if failure := publicationFailure(status, err); failure.Status != "" {
		return failure
	}
	var review struct {
		ID     int64  `json:"id"`
		Commit string `json:"commit_id"`
		State  string `json:"state"`
	}
	states := map[appgithost.PullRequestPublicationAction]string{
		appgithost.PullRequestApprove: "APPROVED", appgithost.PullRequestRequestChanges: "CHANGES_REQUESTED",
	}
	if err := json.Unmarshal([]byte(raw), &review); err != nil || review.ID < 1 || review.Commit != subject.Head || review.State != states[action] {
		return uncertainPublication()
	}
	return appgithost.PullRequestPublicationReceipt{Status: "published", URL: subject.URL + "#pullrequestreview-" + strconv.FormatInt(review.ID, 10)}
}

func publishGitLabReview(post postReview, endpoint string, subject app.PullRequestSubject, action appgithost.PullRequestPublicationAction, body string) appgithost.PullRequestPublicationReceipt {
	switch action {
	case appgithost.PullRequestApprove:
		status, _, err := post(endpoint+"/approve", map[string]string{"sha": subject.Head})
		if failure := publicationFailure(status, err); failure.Status != "" {
			return failure
		}
	case appgithost.PullRequestRequestChanges:
		if failure := gitLabRequestChanges(post, subject); failure.Status != "" {
			return failure
		}
	}
	if body == "" {
		return appgithost.PullRequestPublicationReceipt{Status: "published", URL: subject.URL}
	}
	note := publishHostNote(post, endpoint+"/notes", subject.URL+"#note_", gitLabNoteText(body))
	if action == appgithost.PullRequestComment || note.Status == "published" {
		return note
	}
	return appgithost.PullRequestPublicationReceipt{Status: "partial", URL: subject.URL, Message: note.Message, CanRetryComment: note.Status == "rejected"}
}

func gitLabRequestChanges(post postReview, subject app.PullRequestSubject) appgithost.PullRequestPublicationReceipt {
	const mutation = `mutation RequestChanges($projectPath: ID!, $iid: String!) {
		mergeRequestRequestChanges(input: {projectPath: $projectPath, iid: $iid}) { errors mergeRequest { iid } }
	}`
	number := strconv.FormatInt(subject.Number, 10)
	status, raw, err := post("graphql", map[string]any{"query": mutation,
		"variables": map[string]string{"projectPath": subject.Repository, "iid": number}})
	if status < 200 || status >= 300 {
		return publicationFailure(status, err)
	}
	var result struct {
		Errors []json.RawMessage `json:"errors"`
		Data   struct {
			Outcome struct {
				Errors       []string `json:"errors"`
				MergeRequest struct {
					IID string `json:"iid"`
				} `json:"mergeRequest"`
			} `json:"mergeRequestRequestChanges"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return uncertainPublication()
	}
	if len(result.Errors) != 0 || len(result.Data.Outcome.Errors) != 0 {
		return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: "GitLab rejected the verdict. Check that your account is a reviewer on this merge request."}
	}
	if result.Data.Outcome.MergeRequest.IID != number {
		return uncertainPublication()
	}
	return appgithost.PullRequestPublicationReceipt{}
}

func publishHostNote(post postReview, endpoint, anchor, body string) appgithost.PullRequestPublicationReceipt {
	status, raw, err := post(endpoint, map[string]string{"body": body})
	if failure := publicationFailure(status, err); failure.Status != "" {
		return failure
	}
	var note struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(raw), &note); err != nil || note.ID < 1 {
		return uncertainPublication()
	}
	return appgithost.PullRequestPublicationReceipt{Status: "published", URL: anchor + strconv.FormatInt(note.ID, 10)}
}

func gitLabNoteText(body string) string {
	// GitLab executes quick actions at the start of note lines. Escape the slash
	// so the note stays text even when copied from an agent response.
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t\f\v")
		if strings.HasPrefix(trimmed, "/") {
			lines[i] = line[:len(line)-len(trimmed)] + "\\" + trimmed
		}
	}
	return strings.Join(lines, "\n")
}

func publicationFailure(status int, err error) appgithost.PullRequestPublicationReceipt {
	if status >= 400 && status < 500 && status != 408 {
		message := "The Git host rejected this publication. Check account permissions and the pull request status."
		if status == 409 {
			message = "The Git host rejected the reviewed revision. Reload the pull request diff before continuing."
		}
		return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: message}
	}
	if err != nil || status < 200 || status >= 300 {
		return uncertainPublication()
	}
	return appgithost.PullRequestPublicationReceipt{}
}

func uncertainPublication() appgithost.PullRequestPublicationReceipt {
	return appgithost.PullRequestPublicationReceipt{Status: "unknown", Message: "The Git host did not confirm publication. Check the pull request on its host before trying again."}
}

func writeAPI(ctx context.Context, dir, cli, host, endpoint string, payload []byte) (int, string, error) {
	return sendAPI(ctx, dir, cli, host, "POST", endpoint, payload)
}

func sendAPI(ctx context.Context, dir, cli, host, method, endpoint string, payload []byte) (int, string, error) {
	flags := []string{"--include"}
	if payload != nil {
		flags = append(flags, "--input", "-", "--header", "Content-Type: application/json")
	}
	cmd := apiCommand(ctx, dir, cli, host, method, endpoint, flags...)
	if payload != nil {
		cmd.Stdin = bytes.NewReader(payload)
	}
	out := &limitedResponse{}
	cmd.Stdout = out
	runErr := cmd.Run()
	status, body, err := parsePublicationResponse(out.buf.String())
	return status, body, errors.Join(runErr, err)
}

func parsePublicationResponse(raw string) (int, string, error) {
	response := bufio.NewReader(strings.NewReader(raw))
	statusLine, err := response.ReadString('\n')
	if err != nil {
		return 0, "", err
	}
	fields := strings.Fields(statusLine)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return 0, "", errors.New("missing Git host HTTP status")
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", err
	}
	for {
		line, err := response.ReadString('\n')
		if err != nil {
			return status, "", err
		}
		if line == "\r\n" || line == "\n" {
			body, err := io.ReadAll(response)
			return status, string(body), err
		}
	}
}
