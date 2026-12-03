package git

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

func (Repo) RemoteURLs(ctx context.Context, dir string) ([]string, error) {
	remotes, err := configuredRemotes(ctx, dir)
	if err != nil {
		return nil, err
	}
	var urls []string
	for _, remote := range remotes {
		urls = append(urls, remote.url)
	}
	return urls, nil
}

type configuredRemote struct{ name, url string }

func configuredRemotes(ctx context.Context, dir string) ([]configuredRemote, error) {
	out, err := run(ctx, dir, "config", "--local", "--null", "--get-regexp", `^remote\..*\.url$`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	var remotes []configuredRemote
	for record := range strings.SplitSeq(out, "\x00") {
		if key, value, ok := strings.Cut(record, "\n"); ok {
			remotes = append(remotes, configuredRemote{name: strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url"), url: value})
		}
	}
	return remotes, nil
}

func (Repo) ParsePullRequestPatch(ctx context.Context, root, raw string) ([]app.PullRequestFile, error) {
	if raw == "" {
		return []app.PullRequestFile{}, nil
	}
	if !strings.HasPrefix(raw, "diff --git ") {
		return nil, errors.New("missing Git patch header")
	}
	sections := strings.Split(raw, "\ndiff --git ")
	// --numstat parses and validates the patch with Git's path quoting rules.
	// With no --apply it never writes to the index or working tree.
	cmd := exec.CommandContext(ctx, "git", "apply", "--numstat", "-z", "--allow-empty", "-")
	cmd.Dir, cmd.Stdin = root, strings.NewReader(raw)
	stat, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	records := strings.Split(strings.TrimSuffix(string(stat), "\x00"), "\x00")
	if len(sections) != len(records) {
		return nil, errors.New("patch file count disagrees with its headers")
	}
	files := make([]app.PullRequestFile, 0, len(sections))
	for i, record := range records {
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			return nil, errors.New("patch contains a file with no path")
		}
		section := sections[i]
		if i > 0 {
			section = "diff --git " + section
		}
		if i < len(sections)-1 {
			section += "\n"
		}
		files = append(files, app.PullRequestFile{Path: parts[2], Diff: section})
	}
	return files, nil
}
