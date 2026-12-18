package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestCheckoutPullRequestFetchesForkHeadWithoutMovingLocalRefs(t *testing.T) {
	for _, provider := range []struct{ host, url, ref string }{
		{"github.com", "git@github.com:acme/service.git", "refs/pull/17/head"},
		{"gitlab.com", "git@gitlab.com:acme/service.git", "refs/merge-requests/17/head"},
	} {
		t.Run(provider.host, func(t *testing.T) {
			ctx := context.Background()
			root := newRepo(t)
			group := filepath.Dir(root)
			fork, remote := filepath.Join(group, "fork"), filepath.Join(group, "target.git")
			sh(t, group, "clone", "-q", "--bare", root, remote)
			sh(t, group, "clone", "-q", root, fork)
			write(t, filepath.Join(fork, "a.txt"), "from the fork\n")
			sh(t, fork, "commit", "-qam", "fork commit")
			sh(t, fork, "push", "-q", remote, "HEAD:"+provider.ref)
			revision := func(dir, ref string) string {
				t.Helper()
				cmd := exec.Command("git", "-C", dir, "rev-parse", ref)
				raw, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(raw))
			}
			original := revision(root, "HEAD")
			head := revision(fork, "HEAD")
			sh(t, root, "remote", "add", "unrelated", "git@"+provider.host+":acme/other.git")
			sh(t, root, "remote", "add", "upstream", provider.url)
			sh(t, root, "config", "url.file://"+remote+".insteadOf", provider.url)
			sh(t, root, "config", "--unset-all", "remote.upstream.fetch")
			sh(t, root, "config", "remote.upstream.fetch", "+"+provider.ref+":refs/remotes/upstream/pull-17")
			sh(t, root, "update-ref", "refs/remotes/upstream/pull-17", original)
			write(t, filepath.Join(root, ".git", "FETCH_HEAD"), "existing fetch state\n")
			write(t, filepath.Join(root, "a.txt"), "dirty original\n")
			target := githost.PullRequestCheckoutTarget{Repository: githost.HostedRepository{Host: provider.host, Repository: "acme/service"}, Number: 17, Head: head}
			where := filepath.Join(group, "review")
			wt, err := (Repo{}).AddPullRequestWorktree(ctx, root, where, "chamber/review", target)
			if err != nil || wt.Base != head || revision(where, "HEAD") != head || revision(root, "HEAD") != original {
				t.Fatalf("worktree %+v: %v", wt, err)
			}
			if raw, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(raw) != "dirty original\n" {
				t.Fatalf("original checkout changed: %q", raw)
			}
			if raw, _ := os.ReadFile(filepath.Join(root, ".git", "FETCH_HEAD")); string(raw) != "existing fetch state\n" || revision(root, "refs/remotes/upstream/pull-17") != original {
				t.Fatalf("ordinary fetch state changed: %q", raw)
			}
			changed := target
			changed.Head = original
			stale := filepath.Join(group, "stale")
			if _, err := (Repo{}).AddPullRequestWorktree(ctx, root, stale, "chamber/stale", changed); !errors.Is(err, app.ErrPullRequestChanged) {
				t.Fatalf("changed pull request returned %v", err)
			}
			if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("checkout of a changed ref left a folder: %v", err)
			}
			if refs, err := run(ctx, root, "for-each-ref", "--format=%(refname)", "refs/go-chamber/"); err != nil || refs != "" {
				t.Fatalf("temporary refs %q, %v", refs, err)
			}
		})
	}
}
