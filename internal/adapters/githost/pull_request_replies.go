package githost

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

var gitLabDiscussionID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type gitLabDiscussion struct {
	ID    string          `json:"id"`
	Notes []hostedComment `json:"notes"`
}

func (c CLI) ReplyPullRequest(ctx context.Context, dir string, ref app.PullRequestRef, input appgithost.PullRequestReplyInput) appgithost.PullRequestPublicationReceipt {
	cli, endpoint := pullRequestEndpoint(ref)
	kind, comment := parseActivityCommentID(input.Comment)
	if comment == 0 || cli == "" {
		return rejectedThread()
	}
	read := c.activityReader(dir, cli, ref.Host)
	var viewer activityActor
	if err := read(ctx, "user", &viewer); err != nil || viewer.ID < 1 {
		return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: "Sign in to the Git host before replying."}
	}
	post := c.postReview(ctx, dir, cli, ref.Host)
	switch {
	case cli == "gh" && kind == "inline" && input.Discussion == "":
		return replyGitHub(ctx, read, post, ref, endpoint, comment, viewer.ID, input.Body)
	case cli == "glab" && kind == "note" && gitLabDiscussionID.MatchString(input.Discussion):
		return replyGitLab(ctx, read, post, ref, endpoint+"/discussions/"+input.Discussion, comment, viewer.ID, input)
	default:
		return rejectedThread()
	}
}

func replyGitHub(ctx context.Context, read activityReader, post postReview, ref app.PullRequestRef, endpoint string, comment, viewer int64, body string) appgithost.PullRequestPublicationReceipt {
	lookup := func(id int64) (hostedComment, bool) {
		var value hostedComment
		resource := "repos/" + ref.Repository + "/pulls/comments/" + strconv.FormatInt(id, 10)
		err := read(ctx, resource, &value)
		return value, err == nil && value.ID == id && strings.EqualFold(value.PullRequestURL, "https://api.github.com/"+endpoint)
	}
	root, found := lookup(comment)
	if !found {
		return rejectedThread()
	}
	if root.InReplyTo > 0 {
		root, found = lookup(root.InReplyTo)
		if !found || root.InReplyTo != 0 {
			return rejectedThread()
		}
	}
	status, raw, err := post(endpoint+"/comments/"+strconv.FormatInt(root.ID, 10)+"/replies", map[string]string{"body": body})
	if failure := publicationFailure(status, err); failure.Status != "" {
		return failure
	}
	var saved hostedComment
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.ID < 1 || saved.InReplyTo != root.ID ||
		!strings.EqualFold(saved.PullRequestURL, "https://api.github.com/"+endpoint) {
		return uncertainPublication()
	}
	item := saved.activity(ref, "inline", viewer)
	return appgithost.PullRequestPublicationReceipt{Status: "published", URL: item.URL, Activity: &item}
}

func replyGitLab(ctx context.Context, read activityReader, post postReview, ref app.PullRequestRef, endpoint string, comment, viewer int64, input appgithost.PullRequestReplyInput) appgithost.PullRequestPublicationReceipt {
	var discussion gitLabDiscussion
	if err := read(ctx, endpoint, &discussion); err != nil || discussion.ID != input.Discussion || len(discussion.Notes) == 0 {
		return rejectedThread()
	}
	root := discussion.Notes[0]
	if root.ID < 1 || root.System || root.Internal || !slices.ContainsFunc(discussion.Notes, func(note hostedComment) bool {
		return note.ID == comment && !note.System && !note.Internal
	}) {
		return rejectedThread()
	}
	status, raw, err := post(endpoint+"/notes", map[string]string{"body": gitLabNoteText(input.Body)})
	if failure := publicationFailure(status, err); failure.Status != "" {
		return failure
	}
	var saved hostedComment
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.ID < 1 || saved.System || saved.Internal {
		return uncertainPublication()
	}
	item := saved.activity(ref, "note", viewer)
	item.Parent = "note-" + strconv.FormatInt(root.ID, 10)
	item.Discussion = discussion.ID
	item.CanReply = true
	return appgithost.PullRequestPublicationReceipt{Status: "published", URL: item.URL, Activity: &item}
}

func rejectedThread() appgithost.PullRequestPublicationReceipt {
	return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: "This reply thread is unavailable on the pull request. Refresh the activity before trying again."}
}
