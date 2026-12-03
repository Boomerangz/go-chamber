package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (r Repo) RecordScheduledWorktree(ctx context.Context, wt domain.Worktree, runID string) error {
	identity, err := scheduledDirectoryIdentity(wt.Path, runID)
	if err != nil {
		return err
	}
	path, err := r.scheduledWorktreeMarker(ctx, wt)
	if err != nil {
		return err
	}
	marker, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(marker, identity)
	return errors.Join(err, marker.Close())
}

func (r Repo) CheckScheduledWorktree(ctx context.Context, wt domain.Worktree, runID string) error {
	identity, err := scheduledDirectoryIdentity(wt.Path, runID)
	if err != nil {
		return err
	}
	path, err := r.scheduledWorktreeMarker(ctx, wt)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(identity)) {
		return app.ErrScheduledWorktreeChanged
	}
	marker, err := os.ReadFile(path)
	if err != nil || string(marker) != identity {
		return app.ErrScheduledWorktreeChanged
	}
	state, _, err := runCapped(ctx, wt.Path, 1, "status", "--porcelain=v1", "--untracked-files=normal", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if state != "" {
		return app.ErrWorktreeDirty
	}
	current, err := scheduledDirectoryIdentity(wt.Path, runID)
	if err == nil && current != identity {
		return app.ErrScheduledWorktreeChanged
	}
	return err
}

func scheduledDirectoryIdentity(path, runID string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", app.ErrScheduledWorktreeChanged, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return "", app.ErrScheduledWorktreeChanged
	}
	return fmt.Sprintf("%s\n%d:%d", runID, stat.Dev, stat.Ino), nil
}

func (r Repo) scheduledWorktreeMarker(ctx context.Context, wt domain.Worktree) (string, error) {
	common, err := run(ctx, wt.Repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	root, err := r.Toplevel(ctx, wt.Path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", app.ErrScheduledWorktreeChanged, err)
	}
	registeredRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(wt.Path)
	if err != nil || root != registeredRoot {
		return "", app.ErrScheduledWorktreeChanged
	}
	branch, err := run(ctx, wt.Path, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || strings.TrimSpace(branch) != "refs/heads/"+wt.Branch {
		return "", app.ErrScheduledWorktreeChanged
	}
	admin, err := run(ctx, wt.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	admin, err = filepath.EvalSymlinks(strings.TrimSuffix(admin, "\n"))
	if err != nil {
		return "", err
	}
	common, err = filepath.EvalSymlinks(strings.TrimSuffix(common, "\n"))
	if err != nil {
		return "", err
	}
	if filepath.Dir(admin) != filepath.Join(common, "worktrees") {
		return "", app.ErrScheduledWorktreeChanged
	}
	return filepath.Join(admin, "go-chamber-scheduled-run"), nil
}

func (Repo) PruneScheduledWorktreeBranch(ctx context.Context, wt domain.Worktree) (bool, error) {
	ref := "refs/heads/" + wt.Branch
	refs, err := run(ctx, wt.Repo, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(worktreepath)", ref)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(refs, "\n") {
		name, fields, _ := strings.Cut(line, "\x00")
		if name != ref {
			continue
		}
		tip, checkout, _ := strings.Cut(fields, "\x00")
		if tip != wt.Base || checkout != "" {
			return false, nil
		}
		// A concurrent commit must never be removed by branch cleanup.
		_, err := run(ctx, wt.Repo, "update-ref", "-d", ref, tip)
		return err == nil, err
	}
	return true, nil
}
