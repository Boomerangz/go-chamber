package githost

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

type githubReferenceSource struct {
	Type  string `json:"type"`
	Issue struct {
		Number        int64     `json:"number"`
		Title         string    `json:"title"`
		HTMLURL       string    `json:"html_url"`
		RepositoryURL string    `json:"repository_url"`
		PullRequest   *struct{} `json:"pull_request"`
	} `json:"issue"`
}

func githubTimelineReference(source githubReferenceSource, date time.Time, author string) (appgithost.PullRequestActivityItem, bool) {
	if source.Type != "issue" || source.Issue.Number < 1 {
		return appgithost.PullRequestActivityItem{}, false
	}
	issue := source.Issue
	link := issue.HTMLURL
	kind, route := appgithost.GitBoardIssues, "/issues/"
	if issue.PullRequest != nil {
		kind, route = appgithost.GitBoardPullRequests, "/pull/"
	}
	if link == "" {
		project, ok := strings.CutPrefix(issue.RepositoryURL, "https://api.github.com/repos/")
		if !ok {
			return appgithost.PullRequestActivityItem{}, false
		}
		link = "https://github.com/" + project + route + strconv.FormatInt(issue.Number, 10)
	}
	target, err := appgithost.ParseGitBoardItemURL(link)
	if err != nil || target.Host != "github.com" || target.Number != issue.Number || target.Kind != kind {
		return appgithost.PullRequestActivityItem{}, false
	}
	target.Title = issue.Title
	// GitHub cross-reference events do not carry an event ID.
	key := sha256.Sum256([]byte(target.URL + "\x00" + date.Format(time.RFC3339Nano) + "\x00" + author))
	return appgithost.PullRequestActivityItem{ID: fmt.Sprintf("reference-%x", key[:12]), Kind: "event", Date: date, Author: author,
		Body: "mentioned this item in", Reference: &target}, true
}

// GitLab system-note bodies are emitted as "mentioned in issue project#123" or
// "mentioned in merge request !123", with a relative or fully qualified project path.
var gitLabNoteReference = regexp.MustCompile(`(?i)^mentioned in (?:(issue|merge request) )?(/?[a-z0-9_.-]+(?:/[a-z0-9_.-]+)*)?([#!])([1-9][0-9]*)$`)

func gitLabTimelineReference(repo, body string) *appgithost.GitBoardReference {
	match := gitLabNoteReference.FindStringSubmatch(strings.TrimSpace(body))
	if match == nil {
		return nil
	}
	label, project, marker, number := strings.ToLower(match[1]), match[2], match[3], match[4]
	if (label == "issue" && marker != "#") || (label == "merge request" && marker != "!") {
		return nil
	}
	switch {
	case project == "":
		project = repo
	case strings.HasPrefix(project, "/"):
		project = strings.TrimPrefix(project, "/")
	case !strings.Contains(project, "/"):
		if slash := strings.LastIndexByte(repo, '/'); slash >= 0 {
			project = repo[:slash+1] + project
		}
	}
	route := "/-/issues/"
	if marker == "!" {
		route = "/-/merge_requests/"
	}
	target, err := appgithost.ParseGitBoardItemURL("https://gitlab.com/" + project + route + number)
	if err != nil {
		return nil
	}
	return &target
}
