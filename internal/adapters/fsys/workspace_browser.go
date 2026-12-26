package fsys

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/igorzygin/dsx/internal/app/sessionio"
)

type WorkspaceBrowserFS struct{}

func (WorkspaceBrowserFS) List(ctx context.Context, rootDir, rel string, opts sessionio.WorkspaceListOptions) (sessionio.WorkspaceList, error) {
	if err := ctx.Err(); err != nil {
		return sessionio.WorkspaceList{}, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return sessionio.WorkspaceList{}, sessionio.ErrWorkspaceNotFound
		}
		return sessionio.WorkspaceList{}, err
	}
	defer func() { _ = root.Close() }()

	target := "."
	if rel != "" {
		target = rel
	}
	info, err := root.Stat(target)
	if err != nil {
		return sessionio.WorkspaceList{}, mapRootErr(err)
	}
	if !info.IsDir() {
		return sessionio.WorkspaceList{}, sessionio.ErrWorkspaceNotDir
	}

	dirFile, err := root.Open(target)
	if err != nil {
		return sessionio.WorkspaceList{}, mapRootErr(err)
	}
	defer func() { _ = dirFile.Close() }()

	dirEntries, err := dirFile.ReadDir(-1)
	if err != nil {
		return sessionio.WorkspaceList{}, err
	}

	entries := make([]sessionio.WorkspaceEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		if err := ctx.Err(); err != nil {
			return sessionio.WorkspaceList{}, err
		}
		name := de.Name()
		if !opts.Hidden && strings.HasPrefix(name, ".") {
			continue
		}
		entryPath := name
		if rel != "" {
			entryPath = path.Join(rel, name)
		}
		entry := sessionio.WorkspaceEntry{
			Name: name,
			Path: entryPath,
		}
		if de.Type()&fs.ModeSymlink != 0 {
			// Verify symlink resolves inside root; otherwise mark as "other".
			st, serr := root.Stat(entryPath)
			if serr != nil {
				entry.Kind = "other"
				entries = append(entries, entry)
				continue
			}
			if st.IsDir() {
				entry.Kind = "dir"
			} else if st.Mode().IsRegular() {
				entry.Kind = "file"
				entry.Size = st.Size()
				entry.ModifiedAt = st.ModTime().UTC()
				entry.Preview = sessionio.ClassifyWorkspacePreview(entryPath)
			} else {
				entry.Kind = "other"
			}
			entries = append(entries, entry)
			continue
		}

		if de.IsDir() {
			entry.Kind = "dir"
		} else if de.Type().IsRegular() {
			entry.Kind = "file"
			if st, serr := de.Info(); serr == nil {
				entry.Size = st.Size()
				entry.ModifiedAt = st.ModTime().UTC()
			}
			entry.Preview = sessionio.ClassifyWorkspacePreview(entryPath)
		} else {
			entry.Kind = "other"
		}
		entries = append(entries, entry)
	}

	slices.SortFunc(entries, func(a, b sessionio.WorkspaceEntry) int {
		if (a.Kind == "dir") != (b.Kind == "dir") {
			if a.Kind == "dir" {
				return -1
			}
			return 1
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return strings.Compare(la, lb)
		}
		return strings.Compare(a.Name, b.Name)
	})

	truncated := false
	if opts.Limit > 0 && len(entries) > opts.Limit {
		entries = entries[:opts.Limit]
		truncated = true
	}

	return sessionio.WorkspaceList{
		Path:      rel,
		Entries:   entries,
		Truncated: truncated,
	}, nil
}

func (WorkspaceBrowserFS) Open(ctx context.Context, rootDir, rel string) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, 0, mapRootErr(err)
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(rel)
	if err != nil {
		return nil, 0, mapRootErr(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, mapRootErr(err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, sessionio.ErrWorkspaceNotRegular
	}
	return f, info.Size(), nil
}

func mapRootErr(err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return sessionio.ErrWorkspaceNotFound
	case errors.Is(err, os.ErrPermission):
		return sessionio.ErrWorkspaceOutside
	// stdlib os.Root does not export a sentinel error for path-escape rejections.
	case strings.Contains(err.Error(), "escapes from parent"):
		return sessionio.ErrWorkspaceOutside
	default:
		return err
	}
}
