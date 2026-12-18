package githost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrGitBoardChanged      = errors.New("git board item changed")
	ErrGitBoardDenied       = errors.New("git board update rejected")
	ErrGitBoardMergeBlocked = errors.New("pull request merge blocked")
)

type GitBoardPermissions struct {
	Edit         bool `json:"edit,omitempty"`
	Close        bool `json:"close,omitempty"`
	Reopen       bool `json:"reopen,omitempty"`
	Labels       bool `json:"labels,omitempty"`
	Assignees    bool `json:"assignees,omitempty"`
	Reviewers    bool `json:"reviewers,omitempty"`
	UpdateBranch bool `json:"updateBranch,omitempty"`
	ManageMerge  bool `json:"manageMerge,omitempty"`
	AutoMerge    bool `json:"autoMerge,omitempty"`
}

type GitBoardUpdate struct {
	Action       string `json:"action"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	Revision     string `json:"revision"`
	Reason       string `json:"reason"`
	Head         string `json:"head"`
	BaseBranch   string `json:"baseBranch"`
	MergeMethod  string `json:"mergeMethod"`
	TargetBranch string `json:"targetBranch"`
	QueueEntry   string `json:"queueEntry"`
	AutoMergeAt  string `json:"autoMergeAt"`
}

func (i GitBoardItem) TextRevision() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(i.Title+"\x00"+i.Body)))
}

func (b *GitBoard) Update(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, change GitBoardUpdate) (GitBoardItem, error) {
	if !validBoardKind(kind) || number < 1 {
		return GitBoardItem{}, ErrInvalidGitBoard
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return GitBoardItem{}, err
	}
	issueReason := target.Host == "github.com" && kind == GitBoardIssues
	mergeAction := slices.Contains([]string{"merge", "dequeue", "auto-merge", "cancel-auto-merge"}, change.Action)
	if (!mergeAction && (change.Head != "" || change.MergeMethod != "")) ||
		(!mergeAction && change.Action != "retarget" && change.BaseBranch != "") ||
		(change.Action != "dequeue" && change.QueueEntry != "") ||
		(change.Action != "cancel-auto-merge" && change.AutoMergeAt != "") ||
		(change.Action != "retarget" && change.TargetBranch != "") {
		return GitBoardItem{}, ErrInvalidGitBoard
	}
	switch change.Action {
	case "edit":
		change.Title = strings.TrimSpace(change.Title)
		_, revisionErr := hex.DecodeString(change.Revision)
		if change.Title == "" || utf8.RuneCountInString(change.Title) > 255 || strings.ContainsAny(change.Title, "\x00\n\r") ||
			len(change.Revision) != 2*sha256.Size || revisionErr != nil || change.Reason != "" {
			return GitBoardItem{}, fmt.Errorf("%w: enter a title and load the current preview before editing", ErrInvalidGitBoard)
		}
	case "close", "reopen":
		if change.Title != "" || change.Body != "" || change.Revision != "" {
			return GitBoardItem{}, ErrInvalidGitBoard
		}
		if issueReason && change.Action == "close" {
			if change.Reason != "completed" && change.Reason != "not_planned" {
				return GitBoardItem{}, fmt.Errorf("%w: choose why the issue is closing", ErrInvalidGitBoard)
			}
		} else if change.Reason != "" {
			return GitBoardItem{}, ErrInvalidGitBoard
		}
	case "draft", "ready", "retarget":
		if kind != GitBoardPullRequests || change.Title != "" || change.Body != "" || change.Revision != "" || change.Reason != "" {
			return GitBoardItem{}, ErrInvalidGitBoard
		}
		if change.Action == "retarget" && (!validBoardBranch(change.BaseBranch) || !validBoardBranch(change.TargetBranch) || change.BaseBranch == change.TargetBranch) {
			return GitBoardItem{}, fmt.Errorf("%w: choose a different target branch", ErrInvalidGitBoard)
		}
	case "merge", "dequeue", "auto-merge", "cancel-auto-merge":
		change.Head = strings.ToLower(change.Head)
		if kind != GitBoardPullRequests || !validCheckoutCommit(change.Head) || change.BaseBranch == "" || len(change.BaseBranch) > 1024 ||
			strings.ContainsAny(change.BaseBranch, "\x00\r\n") || change.Title != "" || change.Body != "" || change.Revision != "" || change.Reason != "" {
			return GitBoardItem{}, fmt.Errorf("%w: load the current pull request preview before merging", ErrInvalidGitBoard)
		}
		if !validBoardMergeChange(target.Host, change) {
			return GitBoardItem{}, fmt.Errorf("%w: choose a merge method supported by this host", ErrInvalidGitBoard)
		}
	default:
		return GitBoardItem{}, ErrInvalidGitBoard
	}
	if b.mergeWatcher != nil && target.Host == "github.com" {
		start := change.Action == "auto-merge" || (change.Action == "merge" && change.MergeMethod == "queue")
		if start || change.Action == "dequeue" || change.Action == "cancel-auto-merge" {
			return b.mergeWatcher.update(ctx, func() (GitBoardItem, error) {
				return b.host.UpdateGitBoardItem(ctx, root, target, kind, number, change)
			}, root, target, number, start)
		}
	}
	return b.host.UpdateGitBoardItem(ctx, root, target, kind, number, change)
}

func validBoardMergeChange(host string, change GitBoardUpdate) bool {
	if host == "gitlab.com" {
		return change.Action == "merge" && change.MergeMethod == "project"
	}
	switch change.Action {
	case "dequeue":
		return change.MergeMethod == "" && change.QueueEntry != "" && len(change.QueueEntry) <= 512
	case "cancel-auto-merge":
		_, err := time.Parse(time.RFC3339Nano, change.AutoMergeAt)
		return change.MergeMethod == "" && err == nil
	default:
		return slices.Contains([]string{"merge", "squash", "rebase", "queue"}, change.MergeMethod)
	}
}

func validBoardBranch(name string) bool {
	if name == "" || name == "@" || len(name) > 1024 || strings.ContainsAny(name, " ~^:?*[\\\x7f") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.HasSuffix(name, ".") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' })
}
