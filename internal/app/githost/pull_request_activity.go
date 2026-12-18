package githost

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrPullRequestCommentForbidden = errors.New("you can only change your own comments on this pull request")
	ErrPullRequestCommentChanged   = errors.New("this comment changed on the Git host. Refresh the activity before editing or deleting it")
	ErrPullRequestCommentBusy      = errors.New("another change to this comment is in progress")
)

type PullRequestActivityItem struct {
	ID         string             `json:"id"`
	Kind       string             `json:"kind"`
	Author     string             `json:"author,omitempty"`
	Body       string             `json:"body,omitempty"`
	Date       time.Time          `json:"date"`
	URL        string             `json:"url,omitempty"`
	Commit     string             `json:"commit,omitempty"`
	Verdict    string             `json:"verdict,omitempty"`
	Path       string             `json:"path,omitempty"`
	Line       int                `json:"line,omitempty"`
	Parent     string             `json:"parent,omitempty"`
	Discussion string             `json:"discussion,omitempty"`
	CanReply   bool               `json:"canReply,omitempty"`
	Version    string             `json:"version,omitempty"` // Present only for a comment the viewer can manage.
	Reference  *GitBoardReference `json:"reference,omitempty"`
}

type PullRequestActivityPage struct {
	Items      []PullRequestActivityItem `json:"items"`
	More       bool                      `json:"more"`
	CanComment bool                      `json:"canComment,omitempty"`
}

type PullRequestCommentChange struct {
	URL     string  `json:"url"`
	ID      string  `json:"-"`
	Version string  `json:"version"`
	Body    *string `json:"body,omitempty"` // Nil means delete. The HTTP handler chooses the operation.
}

type PullRequestActivityHost interface {
	ReadPullRequestActivity(context.Context, string, app.PullRequestRef, int) (PullRequestActivityPage, error)
	ChangePullRequestComment(context.Context, string, app.PullRequestRef, PullRequestCommentChange) (*PullRequestActivityItem, error)
}

type PullRequestActivity struct {
	pulls  *PullRequests
	host   PullRequestActivityHost
	mu     sync.Mutex
	writes map[string]struct{}
}

func NewPullRequestActivity(pulls *PullRequests, host PullRequestActivityHost) *PullRequestActivity {
	return &PullRequestActivity{pulls: pulls, host: host, writes: make(map[string]struct{})}
}

func (a *PullRequestActivity) Read(ctx context.Context, id domain.SessionID, url string, page int) (PullRequestActivityPage, error) {
	if page < 1 || page > 10000 {
		return PullRequestActivityPage{}, fmt.Errorf("%w: invalid activity page", app.ErrInvalidPullRequest)
	}
	ref, root, err := a.pulls.target(ctx, id, url)
	if err != nil {
		return PullRequestActivityPage{}, err
	}
	return a.host.ReadPullRequestActivity(ctx, root, ref, page)
}

func (a *PullRequestActivity) Change(ctx context.Context, id domain.SessionID, input PullRequestCommentChange) (*PullRequestActivityItem, error) {
	if err := validateCommentChange(input); err != nil {
		return nil, err
	}
	ref, root, err := a.pulls.target(ctx, id, input.URL)
	if err != nil {
		return nil, err
	}
	return a.changeComment(ref.URL, input.ID, func() (*PullRequestActivityItem, error) {
		return a.host.ChangePullRequestComment(ctx, root, ref, input)
	})
}

func validateCommentChange(input PullRequestCommentChange) error {
	if _, err := hex.DecodeString(input.Version); len(input.Version) != 64 || err != nil {
		return fmt.Errorf("%w: choose a comment from the loaded activity", app.ErrInvalidPullRequest)
	}
	if input.Body != nil && (strings.TrimSpace(*input.Body) == "" || len(*input.Body) > 32<<10) {
		return fmt.Errorf("%w: write a comment up to 32 KiB", app.ErrInvalidPullRequest)
	}
	return nil
}

func (a *PullRequestActivity) changeComment(url, id string, write func() (*PullRequestActivityItem, error)) (*PullRequestActivityItem, error) {
	key := url + "/" + id
	a.mu.Lock()
	if _, busy := a.writes[key]; busy {
		a.mu.Unlock()
		return nil, ErrPullRequestCommentBusy
	}
	a.writes[key] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.writes, key)
		a.mu.Unlock()
	}()
	return write()
}
