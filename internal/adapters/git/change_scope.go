package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

func includesUntracked(scope app.ChangeScope) bool {
	return scope == app.ChangeSession || scope == app.ChangeUncommitted || scope == app.ChangeUnstaged
}

func (Repo) ChangeLocation(ctx context.Context, dir string) app.ChangeLocation {
	branch, _ := run(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	commit, _ := run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
	return app.ChangeLocation{Branch: strings.TrimSpace(branch), Commit: strings.TrimSpace(commit)}
}

func compareChanges(ctx context.Context, dir, base string, scope app.ChangeScope) ([]string, error) {
	switch scope {
	case app.ChangeSession:
		base, err := resolve(ctx, dir, base)
		return []string{base}, err
	case app.ChangeUncommitted, app.ChangeStaged:
		head, err := resolve(ctx, dir, "HEAD")
		if scope == app.ChangeStaged {
			return []string{"--cached", head}, err
		}
		return []string{head}, err
	case app.ChangeUnstaged:
		return nil, nil
	case app.ChangeBranch:
		return branchChanges(ctx, dir, base)
	default:
		return nil, fmt.Errorf("%w: %q", app.ErrChangeScope, scope)
	}
}

func branchChanges(ctx context.Context, dir, base string) ([]string, error) {
	head, err := resolve(ctx, dir, "HEAD")
	if err != nil {
		return nil, err
	}
	if head == emptyTree {
		return []string{head, head}, nil
	}
	if base == "HEAD" {
		for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master"} {
			commit, err := resolve(ctx, dir, ref)
			if err == nil {
				base = commit
				break
			}
		}
		if base == "HEAD" {
			return nil, app.ErrChangeBase
		}
	}
	split, err := run(ctx, dir, "merge-base", head, base)
	if err != nil {
		return nil, errors.Join(app.ErrChangeBase, err)
	}
	return []string{strings.TrimSpace(split), head}, nil
}

func diffArgs(options, compare []string, paths ...string) []string {
	args := append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color"}, options...)
	args = append(args, compare...)
	args = append(args, "--")
	for _, path := range paths {
		args = append(args, ":(literal)"+path)
	}
	return args
}
