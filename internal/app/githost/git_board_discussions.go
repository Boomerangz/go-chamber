package githost

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

type GitBoardDiscussionInput struct {
	Key        string                       `json:"key"`
	Action     PullRequestPublicationAction `json:"action"`
	Body       string                       `json:"body"`
	Head       string                       `json:"head,omitempty"`
	Comment    string                       `json:"comment,omitempty"`
	Discussion string                       `json:"discussion,omitempty"`
}

type GitBoardDiscussionHost interface {
	ReadGitBoardActivity(context.Context, string, HostedRepository, GitBoardKind, int64, int) (PullRequestActivityPage, error)
	PublishGitBoardDiscussion(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardDiscussionInput) (PullRequestPublicationReceipt, error)
	ChangeGitBoardComment(context.Context, string, HostedRepository, GitBoardKind, int64, PullRequestCommentChange) (*PullRequestActivityItem, error)
}

type gitBoardDiscussions struct {
	host    GitBoardDiscussionHost
	journal GitBoardPublicationJournal
	changes *PullRequestActivity
}

func (b *GitBoard) WithDiscussions(host GitBoardDiscussionHost, journal GitBoardPublicationJournal, changes *PullRequestActivity) *GitBoard {
	b.discussions = &gitBoardDiscussions{host: host, journal: journal, changes: changes}
	return b
}

func (b *GitBoard) discussionTarget(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64) (string, HostedRepository, error) {
	if b.discussions == nil || !validBoardKind(kind) || number < 1 {
		return "", HostedRepository{}, ErrInvalidGitBoard
	}
	return b.target(ctx, dir, repo)
}

func (b *GitBoard) Activity(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, page int) (PullRequestActivityPage, error) {
	if page < 1 || page > 10000 {
		return PullRequestActivityPage{}, ErrInvalidGitBoard
	}
	root, target, err := b.discussionTarget(ctx, dir, repo, kind, number)
	if err != nil {
		return PullRequestActivityPage{}, err
	}
	return b.discussions.host.ReadGitBoardActivity(ctx, root, target, kind, number, page)
}

func (b *GitBoard) DiscussionStatus(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, key string) (PullRequestPublicationReceipt, error) {
	_, target, err := b.discussionTarget(ctx, dir, repo, kind, number)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	return loadPublicationStatus(ctx, b.discussions.journal, GitBoardItemURL(target, kind, number), key)
}

func (b *GitBoard) PublishDiscussion(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, input GitBoardDiscussionInput) (PullRequestPublicationReceipt, error) {
	input.Body = strings.TrimSpace(input.Body)
	if err := validatePublication(PullRequestPublicationInput{Key: input.Key, Action: input.Action, Body: input.Body}); err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	if input.Action != PullRequestComment && (kind != GitBoardPullRequests || !validCheckoutCommit(input.Head) || input.Comment != "" || input.Discussion != "") {
		return PullRequestPublicationReceipt{}, fmt.Errorf("%w: load the pull request preview before reviewing", ErrInvalidGitBoard)
	}
	if len(input.Comment) > 32 || len(input.Discussion) > 128 || (input.Discussion != "" && input.Comment == "") {
		return PullRequestPublicationReceipt{}, ErrInvalidGitBoard
	}
	root, target, err := b.discussionTarget(ctx, dir, repo, kind, number)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	return submitPublication(ctx, b.discussions.journal, GitBoardItemURL(target, kind, number), input.Key, input, func() (pullRequestWrite, error) {
		return func(ctx context.Context) PullRequestPublicationReceipt {
			result, err := b.discussions.host.PublishGitBoardDiscussion(ctx, root, target, kind, number, input)
			switch {
			case errors.Is(err, app.ErrPullRequestChanged):
				return PullRequestPublicationReceipt{Status: "stale", Message: "The pull request changed on the host. Refresh the preview before reviewing."}
			case err != nil:
				return PullRequestPublicationReceipt{Status: "rejected", Message: "The current item could not be verified. Refresh the preview before trying again."}
			default:
				return result
			}
		}, nil
	})
}

func (b *GitBoard) ChangeComment(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, change PullRequestCommentChange) (*PullRequestActivityItem, error) {
	if err := validateCommentChange(change); err != nil {
		return nil, err
	}
	root, target, err := b.discussionTarget(ctx, dir, repo, kind, number)
	if err != nil {
		return nil, err
	}
	return b.discussions.changes.changeComment(GitBoardItemURL(target, kind, number), change.ID, func() (*PullRequestActivityItem, error) {
		return b.discussions.host.ChangeGitBoardComment(ctx, root, target, kind, number, change)
	})
}
