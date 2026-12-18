package githost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrPullRequestPublicationConflict = errors.New("this publication ID already belongs to a different review submission")

type PullRequestPublicationAction string

const (
	PullRequestComment        PullRequestPublicationAction = "comment"
	PullRequestApprove        PullRequestPublicationAction = "approve"
	PullRequestRequestChanges PullRequestPublicationAction = "request-changes"
)

type PullRequestPublicationInput struct {
	Key         string                       `json:"key"`
	Action      PullRequestPublicationAction `json:"action"`
	Body        string                       `json:"body"`
	PullRequest *app.PullRequestSelection    `json:"pullRequest,omitempty"`
}

type PullRequestPublicationReceipt struct {
	Status          string                   `json:"status"`
	URL             string                   `json:"url,omitempty"`
	Message         string                   `json:"message,omitempty"`
	CanRetryComment bool                     `json:"canRetryComment,omitempty"`
	Activity        *PullRequestActivityItem `json:"activity,omitempty"`
}

type PullRequestReplyInput struct {
	Key        string `json:"key"`
	URL        string `json:"url"`
	Comment    string `json:"comment"`
	Discussion string `json:"discussion,omitempty"`
	Body       string `json:"body"`
}

type PullRequestPublicationRecord struct {
	Fingerprint string
	Receipt     PullRequestPublicationReceipt
}

type publicationJournal[Scope ~string] interface {
	Load(context.Context, Scope, string) (*PullRequestPublicationRecord, error)
	Reserve(context.Context, Scope, string, string) (bool, error)
	Finish(context.Context, Scope, string, PullRequestPublicationReceipt) error
}

type PullRequestPublicationJournal = publicationJournal[domain.SessionID]
type GitBoardPublicationJournal = publicationJournal[string]

type PullRequestPublisher interface {
	PublishPullRequest(context.Context, string, app.PullRequestSubject, PullRequestPublicationAction, string) PullRequestPublicationReceipt
	ReplyPullRequest(context.Context, string, app.PullRequestRef, PullRequestReplyInput) PullRequestPublicationReceipt
}

type PullRequestPublications struct {
	pulls   *PullRequests
	links   app.NativeReviewRepo
	host    PullRequestPublisher
	journal PullRequestPublicationJournal
}

func NewPullRequestPublications(pulls *PullRequests, links app.NativeReviewRepo, host PullRequestPublisher, journal PullRequestPublicationJournal) *PullRequestPublications {
	return &PullRequestPublications{pulls: pulls, links: links, host: host, journal: journal}
}

func (p *PullRequestPublications) Status(ctx context.Context, id domain.SessionID, key string) (PullRequestPublicationReceipt, error) {
	return loadPublicationStatus(ctx, p.journal, id, key)
}

func loadPublicationStatus[Scope ~string](ctx context.Context, journal publicationJournal[Scope], scope Scope, key string) (PullRequestPublicationReceipt, error) {
	if err := validatePublicationKey(key); err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	record, err := journal.Load(ctx, scope, key)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	if record == nil {
		return PullRequestPublicationReceipt{Status: "not-started"}, nil
	}
	return record.Receipt, nil
}

func (p *PullRequestPublications) Publish(ctx context.Context, id domain.SessionID, input PullRequestPublicationInput) (PullRequestPublicationReceipt, error) {
	input.Body = strings.TrimSpace(input.Body)
	if err := validatePublication(input); err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	selection, err := p.selection(ctx, id, input.PullRequest)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	input.PullRequest = &selection
	return submitPublication(ctx, p.journal, id, input.Key, input, func() (pullRequestWrite, error) {
		preview, err := p.pulls.Selected(ctx, id, selection)
		if err != nil {
			return nil, err
		}
		if input.Action != PullRequestComment && preview.State != "open" && preview.State != "opened" {
			return nil, fmt.Errorf("%w: verdicts can only be published on an open pull request", app.ErrInvalidPullRequest)
		}
		return func(ctx context.Context) PullRequestPublicationReceipt {
			return p.host.PublishPullRequest(ctx, preview.Root, preview.PullRequestSubject, input.Action, input.Body)
		}, nil
	})
}

func (p *PullRequestPublications) Reply(ctx context.Context, id domain.SessionID, input PullRequestReplyInput) (PullRequestPublicationReceipt, error) {
	if err := validatePublicationKey(input.Key); err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	if input.Comment == "" || len(input.Comment) > 32 || len(input.Discussion) > 128 {
		return PullRequestPublicationReceipt{}, fmt.Errorf("%w: choose a comment from a reply thread", app.ErrInvalidPullRequest)
	}
	if strings.TrimSpace(input.Body) == "" || len(input.Body) > 32<<10 {
		return PullRequestPublicationReceipt{}, fmt.Errorf("%w: write a reply up to 32 KiB", app.ErrInvalidPullRequest)
	}
	ref, err := app.ParsePullRequestURL(input.URL)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	input.URL = ref.URL
	return submitPublication(ctx, p.journal, id, input.Key, input, func() (pullRequestWrite, error) {
		ref, root, err := p.pulls.target(ctx, id, input.URL)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) PullRequestPublicationReceipt {
			return p.host.ReplyPullRequest(ctx, root, ref, input)
		}, nil
	})
}

type pullRequestWrite func(context.Context) PullRequestPublicationReceipt

func submitPublication[Scope ~string](ctx context.Context, journal publicationJournal[Scope], scope Scope, key string, input any, prepare func() (pullRequestWrite, error)) (PullRequestPublicationReceipt, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	digest := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(digest[:])
	if previous, err := journal.Load(ctx, scope, key); err != nil || previous != nil {
		return publicationReceipt(previous, fingerprint, err)
	}
	write, err := prepare()
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	claimed, err := journal.Reserve(ctx, scope, key, fingerprint)
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	if !claimed {
		previous, err := journal.Load(ctx, scope, key)
		return publicationReceipt(previous, fingerprint, err)
	}
	// A disconnected browser can recover the final receipt with the same ID.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	receipt := write(writeCtx)
	journalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if err := journal.Finish(journalCtx, scope, key, receipt); err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	return receipt, nil
}

func publicationReceipt(record *PullRequestPublicationRecord, fingerprint string, err error) (PullRequestPublicationReceipt, error) {
	if err != nil {
		return PullRequestPublicationReceipt{}, err
	}
	if record == nil || record.Fingerprint != fingerprint {
		return PullRequestPublicationReceipt{}, ErrPullRequestPublicationConflict
	}
	return record.Receipt, nil
}

func validatePublicationKey(key string) error {
	_, err := hex.DecodeString(key)
	if len(key) != 32 || err != nil {
		return fmt.Errorf("%w: invalid publication ID", app.ErrInvalidPullRequest)
	}
	return nil
}

func validatePublication(input PullRequestPublicationInput) error {
	if err := validatePublicationKey(input.Key); err != nil {
		return err
	}
	switch input.Action {
	case PullRequestApprove, PullRequestComment, PullRequestRequestChanges:
	default:
		return fmt.Errorf("%w: select a review verdict", app.ErrInvalidPullRequest)
	}
	if input.Body == "" && input.Action != PullRequestApprove {
		return fmt.Errorf("%w: write a comment before publishing", app.ErrInvalidPullRequest)
	}
	if len(input.Body) > 32<<10 {
		return fmt.Errorf("%w: review text exceeds 32 KiB", app.ErrInvalidPullRequest)
	}
	return nil
}

func (p *PullRequestPublications) selection(ctx context.Context, id domain.SessionID, requested *app.PullRequestSelection) (app.PullRequestSelection, error) {
	if requested != nil {
		ref, err := app.ParsePullRequestURL(requested.URL)
		return app.PullRequestSelection{URL: ref.URL, Snapshot: requested.Snapshot}, err
	}
	links, err := p.links.NativeReviewsFor(ctx, id)
	if err != nil {
		return app.PullRequestSelection{}, err
	}
	index := slices.IndexFunc(links, func(link app.NativeReviewLink) bool { return link.ReviewID == id && link.PullRequest != nil })
	if index < 0 || links[index].PullRequestSnapshot == "" {
		return app.PullRequestSelection{}, fmt.Errorf("%w: open the current diff in app.Changes before publishing", app.ErrInvalidPullRequest)
	}
	link := links[index]
	return app.PullRequestSelection{URL: link.PullRequest.URL, Snapshot: link.PullRequestSnapshot}, nil
}
