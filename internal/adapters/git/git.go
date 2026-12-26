// Package git runs the git CLI for worktree sessions and the diff panel.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

// emptyTree is git's well-known empty tree, the base of a repository
// without commits.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Repo implements app.GitRepo with the git binary on PATH.
type Repo struct{}

func (Repo) Toplevel(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ProjectRoot resolves linked worktrees to the repository's main checkout.
func (Repo) ProjectRoot(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(out, "\x00")
	if root, ok := strings.CutPrefix(first, "worktree "); ok && filepath.IsAbs(root) {
		return root, nil
	}
	return "", app.ErrNotRepository
}

func (r Repo) AddWorktree(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
	base, err := r.ResolveWorktreeBase(ctx, repo, "")
	if err != nil {
		return domain.Worktree{}, fmt.Errorf("worktree needs a commit to branch from: %w", err)
	}
	return r.AddWorktreeAt(ctx, repo, path, branch, base)
}

// ResolveWorktreeBase pins the chosen local branch (or current HEAD) before any run starts.
func (Repo) ResolveWorktreeBase(ctx context.Context, dir, branch string) (string, error) {
	ref := "HEAD"
	if branch != "" {
		ref = "refs/heads/" + branch
		if _, err := run(ctx, dir, "check-ref-format", ref); err != nil {
			return "", fmt.Errorf("%w: %q", app.ErrInvalidBranch, branch)
		}
	}
	out, err := run(ctx, dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil && branch != "" && !errors.Is(err, app.ErrNotRepository) {
		return "", fmt.Errorf("%w: %q", app.ErrNoBranch, branch)
	}
	return strings.TrimSpace(out), err
}

func (r Repo) AddWorktreeAt(ctx context.Context, repo, path, branch, base string) (domain.Worktree, error) {
	if branchExists(ctx, repo, branch) {
		if err := notCheckedOut(ctx, repo, branch); err != nil {
			return domain.Worktree{}, err
		}
		return domain.Worktree{}, fmt.Errorf("%w: %s", app.ErrBranchExists, branch)
	}
	if err := freeFolder(path); err != nil {
		return domain.Worktree{}, err
	}
	if _, err := run(ctx, repo, "worktree", "add", "-b", branch, "--", path, base); err != nil {
		return domain.Worktree{}, err
	}
	return domain.Worktree{Repo: repo, Path: path, Branch: branch, Base: base}, nil
}

// ContinueWorktree checks out an existing branch in a new worktree. Its
// base is where the branch left HEAD, so the diff is the branch's own work.
func (Repo) ContinueWorktree(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
	if !branchExists(ctx, repo, branch) {
		return domain.Worktree{}, fmt.Errorf("%w: %s", app.ErrNoBranch, branch)
	}
	if err := notCheckedOut(ctx, repo, branch); err != nil {
		return domain.Worktree{}, err
	}
	base, err := run(ctx, repo, "merge-base", "HEAD", "refs/heads/"+branch)
	if err != nil {
		return domain.Worktree{}, fmt.Errorf("branch %s shares no commit with HEAD: %w", branch, err)
	}
	if err := freeFolder(path); err != nil {
		return domain.Worktree{}, err
	}
	if _, err := run(ctx, repo, "worktree", "add", path, branch); err != nil {
		return domain.Worktree{}, err
	}
	return domain.Worktree{Repo: repo, Path: path, Branch: branch, Base: strings.TrimSpace(base)}, nil
}

func branchExists(ctx context.Context, repo, branch string) bool {
	_, err := run(ctx, repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// notCheckedOut refuses a branch some worktree of repo (the repository's
// own checkout included) has checked out, saying where.
func notCheckedOut(ctx context.Context, repo, branch string) error {
	out, err := run(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	if at, ok := checkedOut(out)[branch]; ok {
		return &app.BranchInUseError{Branch: branch, Path: at}
	}
	return nil
}

// checkedOut reads `git worktree list --porcelain` into the worktree path
// of each checked-out branch.
func checkedOut(out string) map[string]string {
	branches := map[string]string{}
	var path string
	for line := range strings.SplitSeq(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		} else if b, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
			branches[b] = path
		}
	}
	return branches
}

// freeFolder makes way for a worktree at path: it must not be there, and
// its parent is made.
func freeFolder(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%w: %s", app.ErrWorktreeExists, path)
	}
	return os.MkdirAll(filepath.Dir(path), 0o755)
}

func (Repo) RemoveWorktree(ctx context.Context, wt domain.Worktree, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	_, err := run(ctx, wt.Repo, append(args, wt.Path)...)
	// git CLI only reports dirty worktrees via stderr text mentioning "--force".
	if err != nil && strings.Contains(err.Error(), "--force") {
		return fmt.Errorf("%w: %w", app.ErrWorktreeDirty, err)
	}
	return err
}

// DeleteBranch deletes branch from repo, merged or not; git refuses a
// branch a worktree has checked out.
func (Repo) DeleteBranch(ctx context.Context, repo, branch string) error {
	_, err := run(ctx, repo, "branch", "-D", "--", branch)
	return err
}

func (r Repo) Changes(ctx context.Context, dir, base string) ([]app.FileChange, error) {
	return r.ChangesInScope(ctx, dir, base, app.ChangeSession)
}

func (r Repo) ChangesInScope(ctx context.Context, dir, base string, scope app.ChangeScope) ([]app.FileChange, error) {
	root, err := r.Toplevel(ctx, dir)
	if err != nil {
		return nil, err
	}
	dir = root
	compare, err := compareChanges(ctx, dir, base, scope)
	if err != nil {
		return nil, err
	}
	tracked, err := nameStatus(ctx, dir, compare)
	if err != nil {
		return nil, err
	}
	numstat, err := run(ctx, dir, diffArgs([]string{"--numstat", "--find-renames", "-z"}, compare)...)
	if err != nil {
		return nil, err
	}
	counts := parseNumstat(numstat)
	files := make([]app.FileChange, 0, len(tracked))
	for _, t := range tracked {
		f := counts[t.Path]
		f.Status, f.Path, f.From = t.Status, t.Path, t.From
		files = append(files, f)
	}
	if !includesUntracked(scope) {
		return files, nil
	}
	untracked, err := untracked(ctx, dir, "")
	if err != nil {
		return nil, err
	}
	budget := countBudget
	for _, p := range untracked {
		var f app.FileChange
		if budget > 0 {
			var read int64
			f, read = countFile(filepath.Join(dir, p), budget)
			budget -= read
		}
		f.Status, f.Path = "?", p
		files = append(files, f)
	}
	return files, nil
}

// nameStatus lists the tracked changes against base, renames found: a
// renamed file is one change with the path it had before.
func nameStatus(ctx context.Context, dir string, compare []string) ([]app.FileChange, error) {
	out, err := run(ctx, dir, diffArgs([]string{"--name-status", "--find-renames", "-z"}, compare)...)
	if err != nil {
		return nil, err
	}
	return parseNameStatus(out), nil
}

// parseNameStatus reads `git diff --name-status -z`: "M\0path\0", and for
// a rename or copy "R097\0old\0new\0" (the score is dropped).
func parseNameStatus(out string) []app.FileChange {
	var files []app.FileChange
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		status := fields[i]
		if (strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C")) && i+2 < len(fields) {
			files = append(files, app.FileChange{Status: status[:1], From: fields[i+1], Path: fields[i+2]})
			i++
			continue
		}
		files = append(files, app.FileChange{Status: status, Path: fields[i+1]})
	}
	return files
}

// parseNumstat reads `git diff --numstat -z`: "added\tremoved\tpath\0",
// or for a rename "added\tremoved\t\0old\0new\0", with "-" counts for a
// binary file. Counts are keyed by the (new) path.
func parseNumstat(out string) map[string]app.FileChange {
	counts := map[string]app.FileChange{}
	recs := strings.Split(out, "\x00")
	for i := 0; i < len(recs); i++ {
		parts := strings.SplitN(recs[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(recs) {
			path = recs[i+2]
			i += 2
		}
		if parts[0] == "-" {
			counts[path] = app.FileChange{Binary: true}
			continue
		}
		added, _ := strconv.Atoi(parts[0])
		removed, _ := strconv.Atoi(parts[1])
		counts[path] = app.FileChange{Added: added, Removed: removed}
	}
	return counts
}

// countLimit bounds how much of an untracked file is read to count its
// lines; a bigger one is listed without counts.
const countLimit = 4 << 20

// countBudget bounds how much untracked content one listing reads; files
// past it are listed without counts.
var countBudget int64 = 32 << 20

// countFile counts an untracked file's lines as added, the way git's
// numstat would: a NUL byte makes it binary, a last line without a newline
// still counts.
// It reads nothing past budget bytes and returns how much it read.
func countFile(path string, budget int64) (app.FileChange, int64) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > countLimit || info.Size() > budget {
		return app.FileChange{}, 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return app.FileChange{}, 0
	}
	read := int64(len(data))
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return app.FileChange{Binary: true}, read
	}
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return app.FileChange{Added: lines}, read
}

func (r Repo) FileDiff(ctx context.Context, dir, base, path string) (string, error) {
	return r.FileDiffInScope(ctx, dir, base, path, app.ChangeSession)
}

func (r Repo) FileDiffInScope(ctx context.Context, dir, base, path string, scope app.ChangeScope) (string, error) {
	root, err := r.Toplevel(ctx, dir)
	if err != nil {
		return "", err
	}
	dir = root
	compare, err := compareChanges(ctx, dir, base, scope)
	if err != nil {
		return "", err
	}
	// A renamed file diffs against the path it had, so only its edits show.
	tracked, err := nameStatus(ctx, dir, compare)
	if err != nil {
		return "", err
	}
	for _, t := range tracked {
		if t.Path == path && t.From != "" {
			return diff(ctx, dir, diffArgs([]string{"--find-renames"}, compare, t.From, path)...)
		}
	}
	out, err := diff(ctx, dir, diffArgs([]string{"--no-renames"}, compare, path)...)
	if err != nil || out != "" || !includesUntracked(scope) {
		return out, err
	}
	// Only a file git lists as untracked is diffed against /dev/null, so a
	// crafted path can't read anything outside the repository.
	if files, err := untracked(ctx, dir, path); err != nil || len(files) != 1 || files[0] != path {
		return "", err
	}
	out, err = diff(ctx, dir, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--", os.DevNull, path)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		// --no-index exits 1 when the files differ.
		return out, nil
	}
	return out, err
}

// resolve maps base to a commit, or to the empty tree when HEAD is asked
// for in a repository without commits.
// Commits counts the commits on dir's HEAD since base.
func (r Repo) Commits(ctx context.Context, dir, base string) (int, error) {
	out, err := run(ctx, dir, "rev-list", "--count", base+"..HEAD", "--")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("git rev-list: %q: %w", out, err)
	}
	return n, nil
}

// Ahead counts the commits on branch that repo's HEAD doesn't have, and
// names the branch HEAD is on ("HEAD" when detached). A branch that no
// longer exists has nothing to merge.
func (r Repo) Ahead(ctx context.Context, repo, branch string) (int, string, error) {
	head, err := run(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return 0, "", err
	}
	head = strings.TrimSpace(head)
	ref := "refs/heads/" + branch
	if _, err := run(ctx, repo, "rev-parse", "--verify", "-q", ref); err != nil {
		return 0, head, nil
	}
	out, err := run(ctx, repo, "rev-list", "--count", "HEAD.."+ref, "--")
	if err != nil {
		return 0, head, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, head, fmt.Errorf("git rev-list: %q: %w", out, err)
	}
	return n, head, nil
}

func resolve(ctx context.Context, dir, base string) (string, error) {
	if out, err := run(ctx, dir, "rev-parse", "--verify", "-q", "--end-of-options", base+"^{commit}"); err == nil {
		return strings.TrimSpace(out), nil
	} else if errors.Is(err, app.ErrNotRepository) {
		return "", err
	}
	if base == "HEAD" {
		return emptyTree, nil
	}
	return "", fmt.Errorf("unknown base %q", base)
}

func untracked(ctx context.Context, dir, path string) ([]string, error) {
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	if path != "" {
		args = append(args, "--", ":(literal)"+path)
	}
	out, err := run(ctx, dir, args...)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// outputLimit bounds what one git command may print; a listing beyond it
// is refused rather than held in memory.
var outputLimit = 64 << 20

// diffLimit bounds one file's diff; a longer one is cut with a note.
var diffLimit = 2 << 20

var errOutputLimit = errors.New("output over the limit")

// capped keeps the first limit bytes written to it and fails the write
// that goes past them, which stops git.
type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		c.over = true
		return 0, errOutputLimit
	}
	return c.buf.Write(p)
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	out, over, err := runCapped(ctx, dir, outputLimit, args...)
	if over {
		return "", fmt.Errorf("git %s: %w (%d bytes)", args[0], errOutputLimit, outputLimit)
	}
	return out, err
}

// diff runs a git diff, cutting what it prints at diffLimit on a line
// boundary and saying so in a "\ " line, which diff views show as a note.
func diff(ctx context.Context, dir string, args ...string) (string, error) {
	out, over, err := runCapped(ctx, dir, diffLimit, args...)
	if !over {
		return out, err
	}
	if i := strings.LastIndexByte(out, '\n'); i >= 0 {
		out = out[:i+1]
	} else {
		out = ""
	}
	return out + fmt.Sprintf("\\ diff truncated: over %d bytes\n", diffLimit), nil
}

// runCapped runs git, keeping at most limit bytes of its output; over
// reports that it printed more.
func runCapped(ctx context.Context, dir string, limit int, args ...string) (out string, over bool, err error) {
	return runCappedEnv(ctx, dir, limit, nil, args...)
}

func runCappedEnv(ctx context.Context, dir string, limit int, env []string, args ...string) (out string, over bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	stdout := &capped{limit: limit}
	stderr := &capped{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if stdout.over {
			return stdout.buf.String(), true, nil
		}
		msg := strings.TrimSpace(stderr.buf.String())
		if strings.Contains(msg, "not a git repository") {
			return "", false, fmt.Errorf("%w: %s", app.ErrNotRepository, dir)
		}
		return stdout.buf.String(), false, fmt.Errorf("git %s: %s: %w", args[0], msg, err)
	}
	return stdout.buf.String(), stdout.over, nil
}
