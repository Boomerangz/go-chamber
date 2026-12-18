package lsp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/app"
	"golang.org/x/sys/unix"
)

const maxDocumentBytes = 4 << 20

func canonicalWorkspace(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: "workspace root is required"}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: fmt.Sprintf("resolve workspace: %v", err)}
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: fmt.Sprintf("workspace unavailable: %v", err)}
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: "workspace root must be an existing directory"}
	}
	return resolved, nil
}

func readWorkspaceSource(canonicalRoot, rawPath string) (absPath, text string, err error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return "", "", &app.LspError{Code: app.LspErrInvalidArgs, Message: "file_path is required"}
	}
	var rel string
	if filepath.IsAbs(trimmed) {
		resolved, evalErr := filepath.EvalSymlinks(trimmed)
		if evalErr != nil {
			return "", "", &app.LspError{Code: app.LspErrFileOutsideWorkspace, Message: fmt.Sprintf("cannot access file %q: %v", rawPath, evalErr)}
		}
		r, relErr := filepath.Rel(canonicalRoot, resolved)
		if relErr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || !filepath.IsLocal(r) {
			return "", "", &app.LspError{Code: app.LspErrFileOutsideWorkspace, Message: fmt.Sprintf("file %q is outside workspace", rawPath)}
		}
		rel = r
	} else {
		cleaned := filepath.Clean(trimmed)
		if !filepath.IsLocal(cleaned) || cleaned == "." {
			return "", "", &app.LspError{Code: app.LspErrFileOutsideWorkspace, Message: fmt.Sprintf("file %q escapes workspace", rawPath)}
		}
		rel = cleaned
	}

	root, err := os.OpenRoot(canonicalRoot)
	if err != nil {
		return "", "", &app.LspError{Code: app.LspErrWorkspaceRequired, Message: fmt.Sprintf("open workspace root: %v", err)}
	}
	defer func() { _ = root.Close() }()

	f, err := root.OpenFile(rel, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", "", &app.LspError{Code: app.LspErrFileOutsideWorkspace, Message: fmt.Sprintf("open file %q inside workspace: %v", rawPath, err)}
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", "", &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("stat %q: %v", rawPath, err)}
	}
	if !info.Mode().IsRegular() {
		return "", "", &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("%q is not a regular file", rawPath)}
	}
	if info.Size() > maxDocumentBytes {
		return "", "", &app.LspError{Code: app.LspErrMessageTooLarge, Message: fmt.Sprintf("file %q exceeds %d bytes", rawPath, maxDocumentBytes)}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return "", "", &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("read %q: %v", rawPath, err)}
	}
	if len(data) > maxDocumentBytes {
		return "", "", &app.LspError{Code: app.LspErrMessageTooLarge, Message: fmt.Sprintf("file %q exceeds %d bytes", rawPath, maxDocumentBytes)}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", "", &app.LspError{Code: app.LspErrInvalidArgs, Message: fmt.Sprintf("file %q must be valid UTF-8 text without NUL bytes", rawPath)}
	}
	return filepath.Join(canonicalRoot, rel), string(data), nil
}
