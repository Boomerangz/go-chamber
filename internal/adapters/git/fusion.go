package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// SnapshotWorktree records the current checkout using a temporary index.
// The resulting object stays reachable for subsequent turns in the fusion session.
func (r Repo) SnapshotWorktree(ctx context.Context, dir, ref string) (string, error) {
	root, err := r.Toplevel(ctx, dir)
	if err != nil {
		return "", err
	}
	head, err := r.ResolveWorktreeBase(ctx, root, "")
	if err != nil {
		return "", err
	}
	return snapshotWorktree(ctx, root, ref, head, nil)
}

// SnapshotForCleanup retains both the staged tree and the final working
// tree. The latter is the named snapshot, and its parent is the index.
func (r Repo) SnapshotForCleanup(ctx context.Context, wt domain.Worktree, ref string) (string, error) {
	root, err := r.Toplevel(ctx, wt.Path)
	if err != nil {
		return "", err
	}
	project, err := r.ProjectRoot(ctx, wt.Path)
	if err != nil {
		return "", err
	}
	if filepath.Clean(root) == filepath.Clean(project) {
		return "", errors.New("refusing to clean up the primary checkout")
	}
	owner, err := r.ProjectRoot(ctx, wt.Repo)
	if err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(wt.Path)
	if err != nil {
		return "", err
	}
	if filepath.Clean(actual) != filepath.Clean(root) || filepath.Clean(owner) != filepath.Clean(project) {
		return "", errors.New("the checkout no longer matches the recorded worktree")
	}
	branch, err := run(ctx, root, "symbolic-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(branch) != "refs/heads/"+wt.Branch {
		return "", errors.New("the checkout has changed branches")
	}
	head, err := r.ResolveWorktreeBase(ctx, root, "")
	if err != nil {
		return "", err
	}
	indexPath, err := run(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	index, err := os.ReadFile(strings.TrimSpace(indexPath))
	if err != nil {
		return "", err
	}
	_, err = snapshotWorktree(ctx, root, ref, head, index)
	return head, err
}

func snapshotWorktree(ctx context.Context, root, ref, head string, index []byte) (string, error) {
	temp, err := os.MkdirTemp("", "chamber-fusion-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp) //nolint:errcheck // Only this operation's disposable index.
	indexPath := filepath.Join(temp, "index")
	env := append(os.Environ(), "GIT_INDEX_FILE="+indexPath,
		"GIT_AUTHOR_NAME=go-chamber", "GIT_AUTHOR_EMAIL=fusion@localhost",
		"GIT_COMMITTER_NAME=go-chamber", "GIT_COMMITTER_EMAIL=fusion@localhost")
	git := func(args ...string) (string, error) {
		out, over, err := runCappedEnv(ctx, root, 64<<10, env, args...)
		if over {
			return "", errors.New("snapshot output exceeded its limit")
		}
		return strings.TrimSpace(out), err
	}
	parent := head
	if index == nil {
		if _, err := git("read-tree", head); err != nil {
			return "", err
		}
	} else {
		if err := os.WriteFile(indexPath, index, 0o600); err != nil {
			return "", err
		}
		indexTree, err := git("write-tree")
		if err != nil {
			return "", err
		}
		parent, err = git("commit-tree", indexTree, "-p", head, "-m", "Multi-run staged snapshot")
		if err != nil {
			return "", err
		}
	}
	if _, err := git("add", "-A", "--", "."); err != nil {
		return "", err
	}
	tree, err := git("write-tree")
	if err != nil {
		return "", err
	}
	if index != nil {
		modes, err := run(ctx, root, "ls-tree", "-r", "--format=%(objectmode)", tree)
		if err != nil {
			return "", err
		}
		if strings.Contains("\n"+modes, "\n160000\n") {
			return "", errors.New("a nested repository or submodule needs its own backup")
		}
	}
	commit, err := git("commit-tree", tree, "-p", parent, "-m", "Multi-run working snapshot")
	if err != nil {
		return "", err
	}
	if _, err := git("update-ref", ref, commit, ""); err != nil {
		return "", err
	}
	return commit, nil
}

// DeleteSnapshotBranch retains a branch that has moved since the snapshot.
func (r Repo) DeleteSnapshotBranch(ctx context.Context, wt domain.Worktree, head string) error {
	ref := "refs/heads/" + wt.Branch
	out, err := run(ctx, wt.Repo, "for-each-ref", "--format=%(refname) %(objectname)", ref)
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(out, "\n") {
		name, commit, _ := strings.Cut(line, " ")
		if name != ref {
			continue
		}
		if commit != head {
			return fmt.Errorf("branch %s has moved since its snapshot", wt.Branch)
		}
		return r.DeleteBranch(ctx, wt.Repo, wt.Branch)
	}
	return nil
}

func (Repo) FusionPatch(ctx context.Context, dir, base, commit string, limit int) (string, bool, error) {
	return runCapped(ctx, dir, limit, "diff", "--no-ext-diff", "--no-textconv", base, commit, "--")
}
