package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	// ErrNotRepository means the folder is not inside a git repository.
	ErrNotRepository = errors.New("not a git repository")
	// ErrWorktreeDirty means the worktree has changes and removal wasn't forced.
	ErrWorktreeDirty = errors.New("worktree has uncommitted changes")
	// ErrNoWorktree means the session does not work in a worktree it owns.
	ErrNoWorktree = errors.New("session has no worktree")
	// ErrInvalidPath means a diff was asked for a path outside the folder.
	ErrInvalidPath = errors.New("invalid path")
	// ErrInvalidBranch means a branch name has nothing a branch can be made of.
	ErrInvalidBranch = errors.New("invalid branch name")
	// ErrBranchExists means the repository already has the branch.
	ErrBranchExists = errors.New("branch already exists")
	// ErrWorktreeExists means the worktree folder is already there.
	ErrWorktreeExists = errors.New("worktree folder already exists")
	// ErrBranchCheckedOut means the branch is checked out in another
	// worktree, where git won't check it out twice; see BranchInUseError.
	ErrBranchCheckedOut = errors.New("branch is checked out elsewhere")
	// ErrNoBranch means the branch to continue on isn't there.
	ErrNoBranch = errors.New("no such branch")
)

// BranchInUseError says where a branch that can't be checked out again is
// checked out.
type BranchInUseError struct {
	Branch string
	Path   string
}

func (e *BranchInUseError) Error() string {
	return fmt.Sprintf("branch %s is checked out at %s", e.Branch, e.Path)
}

func (e *BranchInUseError) Is(target error) bool { return target == ErrBranchCheckedOut }

// FileChange is one changed file; Status is git's letter (A, M, D, T) or
// "?" for an untracked file. Added and Removed count changed lines (an
// untracked file's lines are all added); a binary file counts none.
type FileChange struct {
	Path string `json:"path"`
	// From is the path a renamed file (Status "R") had before.
	From    string `json:"from,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
}

type ChangeScope string

const (
	ChangeSession     ChangeScope = ""
	ChangeUncommitted ChangeScope = "uncommitted"
	ChangeStaged      ChangeScope = "staged"
	ChangeUnstaged    ChangeScope = "unstaged"
	ChangeBranch      ChangeScope = "branch"
)

var (
	ErrChangeScope = errors.New("unknown change scope")
	ErrChangeBase  = errors.New("could not resolve the base for this branch")
)

func ParseChangeScope(value string) (ChangeScope, error) {
	scope := ChangeScope(value)
	switch scope {
	case ChangeSession, ChangeUncommitted, ChangeStaged, ChangeUnstaged, ChangeBranch:
		return scope, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrChangeScope, value)
	}
}

// Changes is what the session's folder changed against Base.
type Changes struct {
	// Repository is false when the folder is not in a git repository.
	Repository bool `json:"repository"`
	// Root is the repository's top folder; file paths are relative to it.
	Root     string          `json:"root,omitempty"`
	Base     string          `json:"base,omitempty"`
	Files    []FileChange    `json:"files"`
	Location *ChangeLocation `json:"location,omitempty"`
	// Commits counts a worktree branch's commits since Base: until there is
	// one, the branch has nothing to merge.
	Commits int `json:"commits"`
	// Removed is set when the session's worktree folder is gone; Branch is
	// the branch it kept.
	Removed bool   `json:"removed,omitempty"`
	Branch  string `json:"branch,omitempty"`
}

// ChangeLocation identifies the checked-out side of a Git diff.
type ChangeLocation struct {
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// GitRepo is the git operations worktree sessions and the diff panel need.
type GitRepo interface {
	// Toplevel returns the root of the repository containing dir.
	Toplevel(ctx context.Context, dir string) (string, error)
	// AddWorktree adds path on a new branch starting at the repository's
	// HEAD. A branch that exists is refused: with ErrBranchExists, or with
	// a BranchInUseError when it is checked out somewhere.
	AddWorktree(ctx context.Context, repo, path, branch string) (domain.Worktree, error)
	// ContinueWorktree adds path on an existing branch that no worktree has
	// checked out; Base is where the branch left the repository's HEAD.
	ContinueWorktree(ctx context.Context, repo, path, branch string) (domain.Worktree, error)
	// RemoveWorktree removes the worktree; the branch is kept.
	RemoveWorktree(ctx context.Context, wt domain.Worktree, force bool) error
	// DeleteBranch deletes a branch no worktree has checked out, merged or not.
	DeleteBranch(ctx context.Context, repo, branch string) error
	ChangesInScope(ctx context.Context, dir, base string, scope ChangeScope) ([]FileChange, error)
	FileDiffInScope(ctx context.Context, dir, base, path string, scope ChangeScope) (string, error)
	ChangeLocation(ctx context.Context, dir string) ChangeLocation
	// Commits counts the commits on dir's HEAD since base.
	Commits(ctx context.Context, dir, base string) (int, error)
	// Ahead counts the commits on branch that repo's HEAD doesn't have and
	// names the branch HEAD is on; a branch that is gone counts none.
	Ahead(ctx context.Context, repo, branch string) (ahead int, head string, err error)
}

// WorktreeSessions is the session manager subset worktrees need.
type WorktreeSessions interface {
	CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SetWorktree(ctx context.Context, id domain.SessionID, wt *domain.Worktree) (domain.SessionSnapshot, error)
	// RemoveWorktree runs remove on the session's worktree when it may go
	// and records that it is gone.
	RemoveWorktree(ctx context.Context, id domain.SessionID, remove func(domain.Worktree) error) (domain.SessionSnapshot, error)
	DeleteSession(ctx context.Context, id domain.SessionID) error
}

type WorktreesConfig struct {
	Sessions WorktreeSessions
	Git      GitRepo
	// Root holds created worktrees as <Root>/<repo name>/<slug>.
	Root string
	// Folders optionally checks the asked-for folder exists.
	Folders FolderProbe
	// Terminals optionally closes the shells in a removed worktree folder.
	Terminals ShellCloser
}

// ShellCloser closes the shells working in a folder that goes.
type ShellCloser interface {
	// CloseWithin closes the shells in dir or below it; it says how many.
	CloseWithin(dir string) int
}

// Worktrees creates sessions in their own git worktree and reports what a
// session's folder changed.
type Worktrees struct {
	cfg WorktreesConfig
}

func NewWorktrees(cfg WorktreesConfig) *Worktrees { return &Worktrees{cfg: cfg} }

// BranchPrefix namespaces the branches go-chamber creates.
const BranchPrefix = "chamber/"

// Create adds a worktree of the repository containing dir on a new branch
// chamber/<slug> and starts a session in it.
func (w *Worktrees) Create(ctx context.Context, agent domain.AgentKind, dir, name string) (domain.SessionSnapshot, error) {
	return w.start(ctx, agent, dir, name, w.cfg.Git.AddWorktree, true)
}

// CreateFromBranch creates a new worktree from a local base branch, or from HEAD
// when the caller leaves the base empty.
func (w *Worktrees) CreateFromBranch(ctx context.Context, agent domain.AgentKind, dir, name, baseBranch string) (domain.SessionSnapshot, error) {
	if baseBranch == "" {
		return w.Create(ctx, agent, dir, name)
	}
	git, ok := w.cfg.Git.(MultiRunGit)
	if !ok {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: branch selection is unavailable", ErrInvalidBranch)
	}
	return w.start(ctx, agent, dir, name, func(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
		base, err := git.ResolveWorktreeBase(ctx, dir, baseBranch)
		if err != nil {
			return domain.Worktree{}, err
		}
		return git.AddWorktreeAt(ctx, repo, path, branch, base)
	}, true)
}

// Continue is Create on the branch chamber/<slug> that is already there,
// such as the one a removed worktree kept: its work goes on in a new
// worktree and a new session.
func (w *Worktrees) Continue(ctx context.Context, agent domain.AgentKind, dir, name string) (domain.SessionSnapshot, error) {
	return w.start(ctx, agent, dir, name, w.cfg.Git.ContinueWorktree, false)
}

// start adds the worktree and its session; newBranch says add made the
// branch, so a failure takes it back too.
func (w *Worktrees) start(ctx context.Context, agent domain.AgentKind, dir, name string,
	add func(ctx context.Context, repo, path, branch string) (domain.Worktree, error), newBranch bool,
) (domain.SessionSnapshot, error) {
	wt, err := w.add(ctx, dir, name, add)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	snap, err := w.cfg.Sessions.CreateSession(ctx, agent, wt.Path)
	if err == nil {
		snap, err = w.cfg.Sessions.SetWorktree(ctx, snap.ID, &wt)
	}
	if err != nil {
		_ = w.discard(context.WithoutCancel(ctx), wt, newBranch)
		return domain.SessionSnapshot{}, err
	}
	return snap, nil
}

func (w *Worktrees) add(ctx context.Context, dir, name string,
	add func(ctx context.Context, repo, path, branch string) (domain.Worktree, error),
) (domain.Worktree, error) {
	slug := slugify(name)
	if slug == "" {
		return domain.Worktree{}, fmt.Errorf("%w: use latin letters or digits", ErrInvalidBranch)
	}
	if w.cfg.Folders != nil {
		ok, err := w.cfg.Folders.FolderExists(dir)
		if err != nil {
			return domain.Worktree{}, err
		}
		if !ok {
			return domain.Worktree{}, domain.NoFolder(dir)
		}
	}
	repo, err := w.cfg.Git.Toplevel(ctx, dir)
	if err != nil {
		return domain.Worktree{}, err
	}
	path := filepath.Join(w.cfg.Root, filepath.Base(repo), slug)
	return add(ctx, repo, path, BranchPrefix+slug)
}

func (w *Worktrees) discard(ctx context.Context, wt domain.Worktree, deleteBranch bool) error {
	if err := w.cfg.Git.RemoveWorktree(ctx, wt, true); err != nil {
		return err
	}
	if deleteBranch {
		return w.cfg.Git.DeleteBranch(ctx, wt.Repo, wt.Branch)
	}
	return nil
}

// Remove deletes the session's worktree folder; its branch stays for
// merging and the session remembers both. Shells left in the folder close:
// they would work in a folder that is not there. They go before the
// removal is announced, so a client refreshing its terminals on that
// announcement doesn't find them.
func (w *Worktrees) Remove(ctx context.Context, id domain.SessionID, force bool) (domain.SessionSnapshot, error) {
	return w.remove(ctx, id, force, nil)
}

func (w *Worktrees) remove(ctx context.Context, id domain.SessionID, force bool, prepare func(domain.Worktree) error) (domain.SessionSnapshot, error) {
	return w.cfg.Sessions.RemoveWorktree(ctx, id, func(wt domain.Worktree) error {
		if prepare != nil {
			if err := prepare(wt); err != nil {
				return err
			}
		}
		if err := w.cfg.Git.RemoveWorktree(ctx, wt, force); err != nil {
			return err
		}
		if w.cfg.Terminals != nil {
			w.cfg.Terminals.CloseWithin(wt.Path)
		}
		return nil
	})
}

// Delete removes the session; with removeFolder its worktree folder goes
// first (the branch stays), and a folder that can't go keeps the session.
func (w *Worktrees) Delete(ctx context.Context, id domain.SessionID, removeFolder bool) error {
	if removeFolder {
		snap, err := w.cfg.Sessions.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if snap.Worktree != nil && !snap.Worktree.Removed {
			if _, err := w.Remove(ctx, id, false); err != nil {
				return err
			}
		}
	}
	return w.cfg.Sessions.DeleteSession(ctx, id)
}

// Changes lists what the session folder changed: a worktree against the
// commit it branched from, any other folder against HEAD.
func (w *Worktrees) Changes(ctx context.Context, id domain.SessionID) (Changes, error) {
	return w.ChangesInScope(ctx, id, ChangeSession)
}

func (w *Worktrees) ChangesInScope(ctx context.Context, id domain.SessionID, scope ChangeScope) (Changes, error) {
	snap, base, err := w.base(ctx, id)
	if err != nil {
		return Changes{}, err
	}
	if wt := snap.Worktree; wt != nil && wt.Removed {
		return Changes{Base: base, Files: []FileChange{}, Removed: true, Branch: wt.Branch}, nil
	}
	if err := w.checkFolder(snap.Cwd); err != nil {
		return Changes{}, err
	}
	files, err := w.cfg.Git.ChangesInScope(ctx, snap.Cwd, base, scope)
	if errors.Is(err, ErrNotRepository) {
		return Changes{Files: []FileChange{}}, nil
	}
	if err != nil {
		return Changes{}, err
	}
	if files == nil {
		files = []FileChange{}
	}
	root, err := w.cfg.Git.Toplevel(ctx, snap.Cwd)
	if err != nil {
		return Changes{}, err
	}
	commits := 0
	if snap.Worktree != nil {
		if commits, err = w.cfg.Git.Commits(ctx, snap.Cwd, base); err != nil {
			return Changes{}, err
		}
	}
	result := Changes{Repository: true, Root: root, Base: base, Files: files, Commits: commits}
	if location := w.cfg.Git.ChangeLocation(ctx, root); location != (ChangeLocation{}) {
		result.Location = &location
	}
	return result, nil
}

// Unmerged is a worktree branch that a fork's repository hasn't taken in:
// the fork was made after its parent's worktree was removed, so it works in
// the repository while the branch may still hold the parent's commits.
type Unmerged struct {
	Branch string `json:"branch"`
	// Into is the branch the repository is on ("HEAD" when detached).
	Into  string `json:"into"`
	Ahead int    `json:"ahead"`
	// Merge is the command that merges Branch into Into.
	Merge string `json:"merge"`
}

// Unmerged names the branch a fork left behind while it has commits the
// repository doesn't; nil when there is none or it is merged.
func (w *Worktrees) Unmerged(ctx context.Context, id domain.SessionID) (*Unmerged, error) {
	snap, err := w.cfg.Sessions.GetSession(ctx, id)
	if err != nil || snap.ForkOf == "" || snap.Worktree != nil {
		return nil, err
	}
	parent, err := w.cfg.Sessions.GetSession(ctx, snap.ForkOf)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	wt := parent.Worktree
	if wt == nil || !wt.Removed || wt.Repo != snap.Cwd {
		return nil, nil
	}
	ahead, head, err := w.cfg.Git.Ahead(ctx, wt.Repo, wt.Branch)
	if err != nil || ahead == 0 {
		return nil, err
	}
	return &Unmerged{Branch: wt.Branch, Into: head, Ahead: ahead, Merge: mergeCommand(wt.Repo, wt.Branch)}, nil
}

// mergeCommand merges branch in repo from any folder; a repo path a shell
// would split is single-quoted. Branch names go-chamber makes need no quotes.
func mergeCommand(repo, branch string) string {
	if strings.ContainsAny(repo, " \t\n'\"$`\\!*?[]{}()<>|&;#~") {
		repo = "'" + strings.ReplaceAll(repo, "'", `'\''`) + "'"
	}
	return "git -C " + repo + " merge " + branch
}

// FileDiff is the unified diff of one changed file of the session folder.
func (w *Worktrees) FileDiff(ctx context.Context, id domain.SessionID, path string) (string, error) {
	return w.FileDiffInScope(ctx, id, path, ChangeSession)
}

func (w *Worktrees) FileDiffInScope(ctx context.Context, id domain.SessionID, path string, scope ChangeScope) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(path))
	if path == "" || filepath.IsAbs(path) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, path)
	}
	snap, base, err := w.base(ctx, id)
	if err != nil {
		return "", err
	}
	if snap.Worktree != nil && snap.Worktree.Removed {
		return "", domain.ErrWorktreeRemoved
	}
	if err := w.checkFolder(snap.Cwd); err != nil {
		return "", err
	}
	return w.cfg.Git.FileDiffInScope(ctx, snap.Cwd, base, clean, scope)
}

// checkFolder refuses to look at changes of a session folder that went away.
func (w *Worktrees) checkFolder(dir string) error {
	if w.cfg.Folders == nil {
		return nil
	}
	ok, err := w.cfg.Folders.FolderExists(dir)
	switch {
	case err != nil:
		return err
	case !ok:
		return domain.FolderGone(dir)
	}
	return nil
}

func (w *Worktrees) base(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, string, error) {
	snap, err := w.cfg.Sessions.GetSession(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, "", err
	}
	if snap.ChatWorkspace != "" {
		return snap, "", fmt.Errorf("%w: a chat has no project changes", domain.ErrInvalidSession)
	}
	if snap.Worktree != nil {
		return snap, snap.Worktree.Base, nil
	}
	return snap, "HEAD", nil
}

// slugify turns a user-typed name into a branch- and folder-safe slug.
func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), BranchPrefix)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.' && b.Len() > 0:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > 50 {
		s = strings.Trim(s[:50], "-.")
	}
	return strings.ReplaceAll(s, "..", ".")
}

// SetWorktree records (or clears, with nil) the worktree a session works in.
func (m *Manager) SetWorktree(ctx context.Context, id domain.SessionID, wt *domain.Worktree) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	err = s.SetWorktree(wt)
	m.mu.Unlock()
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	return m.announce(ctx, s)
}

// RemoveWorktree records that the session's worktree is gone once remove
// has taken the folder. Every session working in that worktree (a live
// fork shares it) is marked, and their agent processes are closed; a turn
// running in any of them keeps the folder.
func (m *Manager) RemoveWorktree(ctx context.Context, id domain.SessionID, remove func(domain.Worktree) error) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	err = s.WorktreeRemovable()
	wt := s.Worktree()
	m.mu.Unlock()
	if errors.Is(err, domain.ErrInvalidTransition) {
		return domain.SessionSnapshot{}, ErrNoWorktree
	}
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	sharing, err := m.sharingWorktree(ctx, s, wt.Path)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	// Check and hold off new turns in one go, so none starts in the folder
	// between the check and its removal.
	all := append([]*domain.Session{s}, sharing...)
	var held []*domain.Session
	cancel := func() {
		m.mu.Lock()
		for _, o := range held {
			o.CancelWorktreeRemoval()
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	for i, o := range all {
		err := o.StartWorktreeRemoval()
		if err == nil {
			held = append(held, o)
			continue
		}
		if i == 0 || errors.Is(err, domain.ErrSessionBusy) || errors.Is(err, domain.ErrWorktreeRemoving) {
			m.mu.Unlock()
			cancel()
			if errors.Is(err, domain.ErrInvalidTransition) && !errors.Is(err, domain.ErrWorktreeRemoving) {
				err = ErrNoWorktree
			}
			return domain.SessionSnapshot{}, err
		}
	}
	m.mu.Unlock()
	if err := remove(*wt); err != nil {
		cancel()
		return domain.SessionSnapshot{}, err
	}
	var snap domain.SessionSnapshot
	for i, o := range all {
		var stale []*domain.Request
		m.mu.Lock()
		err = o.RemoveWorktree()
		if err == nil {
			stale = m.retire(o)
		}
		m.mu.Unlock()
		m.publishStale(o.ID(), stale)
		if err != nil {
			if i == 0 {
				return domain.SessionSnapshot{}, err
			}
			continue
		}
		got, err := m.announce(ctx, o)
		if err != nil {
			return domain.SessionSnapshot{}, err
		}
		if i == 0 {
			snap = got
		}
	}
	return snap, nil
}

// sharingWorktree returns the other sessions whose live worktree is path.
func (m *Manager) sharingWorktree(ctx context.Context, s *domain.Session, path string) ([]*domain.Session, error) {
	all, err := m.cfg.Repo.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Session
	for _, snap := range all {
		if snap.ID == s.ID() || snap.Worktree == nil || snap.Worktree.Removed || snap.Worktree.Path != path {
			continue
		}
		o, err := m.session(ctx, snap.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// MultiRunGit resolves a branch base commit and adds a worktree rooted at that base.
type MultiRunGit interface {
	ResolveWorktreeBase(ctx context.Context, cwd, branch string) (string, error)
	AddWorktreeAt(ctx context.Context, repo, path, branch, base string) (domain.Worktree, error)
}

// Root returns the configured directory under which managed worktrees are created.
func (w *Worktrees) Root() string { return w.cfg.Root }

// Git returns the configured git adapter.
func (w *Worktrees) Git() GitRepo { return w.cfg.Git }

// Folders returns the configured folder existence probe, if any.
func (w *Worktrees) Folders() FolderProbe { return w.cfg.Folders }

// Sessions returns the configured worktree session service.
func (w *Worktrees) Sessions() WorktreeSessions { return w.cfg.Sessions }

// Terminals returns the configured shell closer, if any.
func (w *Worktrees) Terminals() ShellCloser { return w.cfg.Terminals }

// Session returns the snapshot for id via the worktree manager's configured session store.
func (w *Worktrees) Session(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	return w.cfg.Sessions.GetSession(ctx, id)
}

// StartCustom creates a worktree session using a caller-supplied git worktree creator.
func (w *Worktrees) StartCustom(ctx context.Context, agent domain.AgentKind, dir, name string, create func(ctx context.Context, repo, path, branch string) (domain.Worktree, error), deleteBranchOnError bool) (domain.SessionSnapshot, error) {
	return w.start(ctx, agent, dir, name, create, deleteBranchOnError)
}

// RemoveWithHook removes a session's worktree after running an optional pre-removal callback.
func (w *Worktrees) RemoveWithHook(ctx context.Context, id domain.SessionID, force bool, before func(domain.Worktree) error) (domain.SessionSnapshot, error) {
	return w.remove(ctx, id, force, before)
}

// AddCustom creates a managed worktree using a caller-supplied git checkout callback.
func (w *Worktrees) AddCustom(ctx context.Context, repo, branch string, create func(ctx context.Context, repo, path, branch string) (domain.Worktree, error)) (domain.Worktree, error) {
	return w.add(ctx, repo, branch, create)
}

// Discard removes a managed worktree folder and deletes its branch when requested.
func (w *Worktrees) Discard(ctx context.Context, wt domain.Worktree, force bool) error {
	return w.discard(ctx, wt, force)
}

// SafeCleanupWorktree reports whether wt is a managed worktree inside root
// that can safely be removed without touching project or wt.Repo.
func SafeCleanupWorktree(project, root, cwd string, wt domain.Worktree) bool {
	path := CanonicalWorktreePath(wt.Path)
	return root != "" && path != CanonicalWorktreePath(root) &&
		path == CanonicalWorktreePath(cwd) &&
		PathWithin(CanonicalWorktreePath(root), path) &&
		!PathWithin(path, CanonicalWorktreePath(wt.Repo)) &&
		!PathWithin(path, CanonicalWorktreePath(project)) &&
		strings.HasPrefix(wt.Branch, BranchPrefix)
}

// CanonicalWorktreePath resolves symlinks where possible, falling back cleanly
// when the leaf directory has already been removed.
func CanonicalWorktreePath(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved
	}
	// Recovery can check the same location after Git removed its directory.
	if errors.Is(err, fs.ErrNotExist) {
		clean := filepath.Clean(path)
		parent, err := filepath.EvalSymlinks(filepath.Dir(clean))
		if err == nil {
			return filepath.Join(parent, filepath.Base(clean))
		}
	}
	return filepath.Clean(path)
}

// PathWithin reports whether path is inside (or equal to) parent.
func PathWithin(parent, path string) bool {
	relative, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(relative)
}
