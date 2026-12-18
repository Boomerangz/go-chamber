package sessionio

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	DefaultWorkspaceListLimit = 500
	MaxWorkspaceListLimit     = 2000
	MaxHTMLPreviewBytes       = 2 << 20  // 2 MiB
	MaxPDFPreviewBytes        = 25 << 20 // 25 MiB
)

var (
	ErrWorkspaceOutside     = errors.New("path is outside session workspace")
	ErrWorkspaceNotFound    = errors.New("workspace path not found")
	ErrWorkspaceNotDir      = errors.New("workspace path is not a directory")
	ErrWorkspaceNotRegular  = errors.New("workspace path is not a regular file")
	ErrWorkspaceTooLarge    = errors.New("workspace file exceeds preview limit")
	ErrWorkspaceUnsupported = errors.New("file format does not support preview")
)

type WorkspaceEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Kind       string    `json:"kind"` // dir | file | other
	Size       int64     `json:"size,omitempty"`
	ModifiedAt time.Time `json:"modifiedAt,omitzero"`
	Preview    string    `json:"preview,omitempty"` // markdown | code | image | pdf | html | office | binary
}

type WorkspaceList struct {
	Path      string           `json:"path"`
	Entries   []WorkspaceEntry `json:"entries"`
	Truncated bool             `json:"truncated"`
}

type WorkspaceListOptions struct {
	Hidden bool
	Limit  int
}

type WorkspaceFS interface {
	List(ctx context.Context, root, rel string, opts WorkspaceListOptions) (WorkspaceList, error)
	Open(ctx context.Context, root, rel string) (io.ReadCloser, int64, error)
}

type WorkspaceBrowser struct {
	sessions SessionSnapshotReader
	fs       WorkspaceFS
}

func NewWorkspaceBrowser(sessions SessionSnapshotReader, fs WorkspaceFS) *WorkspaceBrowser {
	return &WorkspaceBrowser{sessions: sessions, fs: fs}
}

func (b *WorkspaceBrowser) List(ctx context.Context, sessionID domain.SessionID, rel string, opts WorkspaceListOptions) (WorkspaceList, error) {
	snap, err := b.sessions.Get(ctx, sessionID)
	if err != nil {
		return WorkspaceList{}, err
	}
	if snap.FolderGone || snap.Cwd == "" {
		return WorkspaceList{}, domain.ErrFolderGone
	}
	clean, err := cleanWorkspaceRel(rel)
	if err != nil {
		return WorkspaceList{}, err
	}
	if opts.Limit <= 0 {
		opts.Limit = DefaultWorkspaceListLimit
	}
	if opts.Limit > MaxWorkspaceListLimit {
		opts.Limit = MaxWorkspaceListLimit
	}
	list, err := b.fs.List(ctx, snap.Cwd, clean, opts)
	if err != nil {
		return WorkspaceList{}, err
	}
	if list.Entries == nil {
		list.Entries = []WorkspaceEntry{}
	}
	return list, nil
}

func (b *WorkspaceBrowser) Open(ctx context.Context, sessionID domain.SessionID, rel string) (io.ReadCloser, int64, string, error) {
	snap, err := b.sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, 0, "", err
	}
	if snap.FolderGone || snap.Cwd == "" {
		return nil, 0, "", domain.ErrFolderGone
	}
	clean, err := cleanWorkspaceRel(rel)
	if err != nil || clean == "" {
		if err == nil {
			err = ErrWorkspaceNotRegular
		}
		return nil, 0, "", err
	}
	rc, size, err := b.fs.Open(ctx, snap.Cwd, clean)
	if err != nil {
		return nil, 0, "", err
	}
	return rc, size, ClassifyWorkspacePreview(clean), nil
}

func cleanWorkspaceRel(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) || strings.ContainsRune(rel, '\\') {
		return "", ErrWorkspaceOutside
	}
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" || trimmed == "." {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", ErrWorkspaceOutside
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ErrWorkspaceOutside
	}
	return cleaned, nil
}

func ClassifyWorkspacePreview(rel string) string {
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "markdown"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "image"
	case ".pdf":
		return "pdf"
	case ".html", ".htm":
		return "html"
	case ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp":
		return "office"
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".json", ".yaml", ".yml", ".toml",
		".css", ".scss", ".sql", ".sh", ".bash", ".zsh", ".py", ".rb", ".rs", ".java", ".c", ".h",
		".cpp", ".hpp", ".txt", ".log", ".csv", ".xml", ".env", ".gitignore":
		return "code"
	default:
		base := strings.ToLower(path.Base(rel))
		if base == "makefile" || base == "dockerfile" || base == "readme" || base == "license" {
			return "code"
		}
		return "binary"
	}
}
