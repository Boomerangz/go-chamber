package fsys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestChatFoldersResolveAliasesAndRemoveOnlyManagedPaths(t *testing.T) {
	ctx := t.Context()
	parent := t.TempDir()
	folders := ChatFolders{Root: filepath.Join(parent, "chats")}
	if key := folders.ChatFolderKey(parent); key != "" {
		t.Fatalf("uncreated chat root returned key %q", key)
	}
	if err := folders.RemoveChatFolder(ctx, "missing"); err != nil {
		t.Fatal(err)
	}
	dir, err := folders.CreateChatFolder(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if key := folders.ChatFolderKey(alias); key != "owner" {
		t.Fatalf("alias key = %q", key)
	}
	if key := folders.ChatFolderKey(parent); key != "" {
		t.Fatalf("outside folder returned key %q", key)
	}
	if _, err := folders.CreateChatFolder(ctx, "../escape"); err == nil {
		t.Fatal("created a folder outside the configured root")
	}
	if err := folders.RemoveChatFolder(ctx, "../alias"); err == nil {
		t.Fatal("accepted a path outside the configured root")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := folders.RemoveChatFolder(canceled, "owner"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled remove = %v", err)
	}
	if err := folders.RemoveChatFolder(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed folder still present: %v", err)
	}
	if _, err := os.Lstat(alias); err != nil {
		t.Fatalf("outside path was removed: %v", err)
	}
}
