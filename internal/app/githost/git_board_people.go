package githost

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

type GitBoardPeopleRole string

const (
	GitBoardAssignees GitBoardPeopleRole = "assignees"
	GitBoardReviewers GitBoardPeopleRole = "reviewers"
)

type GitBoardPerson struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
}

func (role GitBoardPeopleRole) Fits(kind GitBoardKind) bool {
	return (role == GitBoardAssignees && kind == GitBoardIssues) || (role == GitBoardReviewers && kind == GitBoardPullRequests)
}

func (b *GitBoard) People(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, role GitBoardPeopleRole) ([]GitBoardPerson, error) {
	if !role.Fits(kind) || number < 1 {
		return nil, ErrInvalidGitBoard
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return nil, err
	}
	return b.host.ListGitBoardPeople(ctx, root, target, kind, number, role)
}

func (b *GitBoard) ChangePeople(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, role GitBoardPeopleRole,
	change GitBoardSelectionChange,
) (GitBoardSelectionResult, error) {
	if !role.Fits(kind) || number < 1 {
		return GitBoardSelectionResult{}, ErrInvalidGitBoard
	}
	if err := validateBoardSelection(change, func(name string) string {
		if len(name) > 256 || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return ""
		}
		return strings.ToLower(name)
	}); err != nil {
		return GitBoardSelectionResult{}, fmt.Errorf("%w: select each person at most once", err)
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return GitBoardSelectionResult{}, err
	}
	return b.host.ChangeGitBoardPeople(ctx, root, target, kind, number, role, change)
}
