package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/igorzygin/go-chamber/internal/app"
)

// GitCheckouts discovers checkouts beneath a selected project in breadth-first order.
func (r Repo) GitCheckouts(ctx context.Context, root string) ([]string, error) {
	const maxDepth, maxDirectories = 3, 100
	start, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	type folder struct {
		path  string
		depth int
	}
	folders := []folder{{}}
	var result []string
	for index := 0; index < len(folders); index++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parent := folders[index]
		dir := filepath.Join(start, parent.path)
		if index != 0 && checkoutMarker(dir) {
			if top, err := r.Toplevel(ctx, dir); err == nil && top == dir {
				result = append(result, filepath.ToSlash(parent.path))
			}
		}
		if parent.depth == maxDepth || len(folders) == maxDirectories {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil && index == 0 {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != ".git" {
				folders = append(folders, folder{path: filepath.Join(parent.path, entry.Name()), depth: parent.depth + 1})
				if len(folders) == maxDirectories {
					break
				}
			}
		}
	}
	slices.Sort(result)
	return result, nil
}

// GitCheckout resolves a chosen checkout again before use, including after discovery.
func (r Repo) GitCheckout(ctx context.Context, root, checkout string) (string, error) {
	relative := filepath.FromSlash(checkout)
	if !filepath.IsLocal(relative) || relative == "." || filepath.ToSlash(filepath.Clean(relative)) != checkout {
		return "", app.ErrNotRepository
	}
	start, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(start, relative)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir || !checkoutMarker(dir) {
		return "", app.ErrNotRepository
	}
	top, err := r.Toplevel(ctx, dir)
	if err != nil || top != dir {
		return "", app.ErrNotRepository
	}
	return dir, nil
}

func checkoutMarker(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}
