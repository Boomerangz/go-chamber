package githost

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
	"golang.org/x/sync/errgroup"
)

func boardActivityRef(repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) app.PullRequestRef {
	return app.PullRequestRef{Host: repo.Host, Repository: repo.Repository, Number: number, URL: appgithost.GitBoardItemURL(repo, kind, number)}
}

func (c CLI) ReadGitBoardActivity(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64, page int) (appgithost.PullRequestActivityPage, error) {
	ref := boardActivityRef(repo, kind, number)
	if kind == appgithost.GitBoardPullRequests {
		return c.ReadPullRequestActivity(ctx, dir, ref, page)
	}
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.PullRequestActivityPage{}, appgithost.ErrInvalidGitBoard
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	group, ctx := errgroup.WithContext(ctx)
	read := c.activityReader(dir, cli, repo.Host)
	var viewer activityActor
	group.Go(func() error { _ = read(ctx, "user", &viewer); return nil })
	query := "?" + boardPageParams(page).Encode()
	var timeline []githubTimelineEvent
	var discussions []gitLabDiscussion
	group.Go(func() error {
		if cli == "glab" {
			return read(ctx, endpoint+"/discussions"+query, &discussions)
		}
		if _, err := readBoardRecord(ctx, read, cli, endpoint, kind, number); err != nil {
			return err
		}
		return read(ctx, endpoint+"/timeline"+query, &timeline)
	})
	if err := group.Wait(); err != nil {
		return appgithost.PullRequestActivityPage{}, err
	}
	result := appgithost.PullRequestActivityPage{Items: []appgithost.PullRequestActivityItem{}, CanComment: viewer.ID > 0, More: len(timeline) == boardPageSize || len(discussions) == boardPageSize}
	if cli == "glab" {
		result.Items = append(result.Items, gitLabDiscussionActivity(ref, discussions, viewer.ID)...)
	} else {
		result.Items = githubTimelineActivity(ref, kind, timeline, viewer.ID)
	}
	return result, nil
}

func (c CLI) PublishGitBoardDiscussion(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	input appgithost.GitBoardDiscussionInput,
) (appgithost.PullRequestPublicationReceipt, error) {
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.PullRequestPublicationReceipt{}, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	record, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.PullRequestPublicationReceipt{}, err
	}
	ref := boardActivityRef(repo, kind, number)
	if input.Action != appgithost.PullRequestComment {
		item := record.item(repo, kind)
		if kind != appgithost.GitBoardPullRequests || item.Head != input.Head || item.State != "open" {
			return appgithost.PullRequestPublicationReceipt{}, app.ErrPullRequestChanged
		}
		subject := app.PullRequestSubject{PullRequestRef: ref, PullRequestMetadata: app.PullRequestMetadata{Head: item.Head, State: item.State}}
		return c.PublishPullRequest(ctx, dir, subject, input.Action, input.Body), nil
	}
	reply := appgithost.PullRequestReplyInput{Comment: input.Comment, Discussion: input.Discussion, Body: input.Body}
	if kind == appgithost.GitBoardPullRequests && input.Comment != "" {
		return c.ReplyPullRequest(ctx, dir, ref, reply), nil
	}
	var viewer activityActor
	if err := read(ctx, "user", &viewer); err != nil || viewer.ID < 1 {
		return appgithost.PullRequestPublicationReceipt{Status: "rejected", Message: "Sign in to the Git host before commenting."}, nil
	}
	post := c.postReview(ctx, dir, cli, repo.Host)
	if input.Comment != "" {
		noteKind, comment := parseActivityCommentID(input.Comment)
		if cli != "glab" || noteKind != "note" || comment < 1 || !gitLabDiscussionID.MatchString(input.Discussion) {
			return rejectedThread(), nil
		}
		return replyGitLab(ctx, read, post, ref, endpoint+"/discussions/"+input.Discussion, comment, viewer.ID, reply), nil
	}
	return publishBoardNote(post, ref, cli, endpoint, input.Body, viewer.ID), nil
}

func publishBoardNote(post postReview, ref app.PullRequestRef, cli, endpoint, body string, viewer int64) appgithost.PullRequestPublicationReceipt {
	path, kind := githubIssue(ref)+"/comments", "comment"
	if cli == "glab" {
		path, kind, body = endpoint+"/notes", "note", gitLabNoteText(body)
	}
	status, raw, err := post(path, map[string]string{"body": body})
	if failure := publicationFailure(status, err); failure.Status != "" {
		if failure.Status == "rejected" {
			failure.Message = "The Git host rejected this comment. Check your account permissions and the item status."
		}
		return failure
	}
	var saved hostedComment
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved.ID < 1 || saved.Body == "" || saved.System || saved.Internal ||
		(cli == "gh" && !strings.EqualFold(saved.IssueURL, "https://api.github.com/"+githubIssue(ref))) {
		return uncertainPublication()
	}
	item := saved.activity(ref, kind, viewer)
	return appgithost.PullRequestPublicationReceipt{Status: "published", URL: item.URL, Activity: &item}
}

func (c CLI) ChangeGitBoardComment(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64,
	change appgithost.PullRequestCommentChange,
) (*appgithost.PullRequestActivityItem, error) {
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return nil, appgithost.ErrInvalidGitBoard
	}
	if cli == "gh" && kind == appgithost.GitBoardIssues {
		if prefix, _, _ := strings.Cut(change.ID, "-"); prefix != "comment" {
			return nil, appgithost.ErrInvalidGitBoard
		}
		readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := readBoardRecord(readCtx, c.activityReader(dir, cli, repo.Host), cli, endpoint, kind, number); err != nil {
			return nil, err
		}
	}
	return c.changeHostedComment(ctx, dir, cli, endpoint, boardActivityRef(repo, kind, number), change)
}
