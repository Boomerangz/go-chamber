package nativetools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/sys/unix"
)

// Minimal valid headers for http.DetectContentType.
var (
	samplePNG  = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	sampleJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	sampleGIF  = []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	sampleWebP = []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00")
)

func readImageCall(path string) domain.ModelToolCall {
	raw, _ := json.Marshal(map[string]string{"path": path})
	return domain.ModelToolCall{Name: "read_image", Arguments: raw}
}

func TestReadImageFormatsAndWrongExtension(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}

	cases := []struct {
		name string
		data []byte
		mime string
	}{
		{"a.png", samplePNG, "image/png"},
		{"b.jpg", sampleJPEG, "image/jpeg"},
		{"c.gif", sampleGIF, "image/gif"},
		{"d.webp", sampleWebP, "image/webp"},
		{"disguised.txt", samplePNG, "image/png"},
	}

	for _, tc := range cases {
		if err := os.WriteFile(filepath.Join(dir, tc.name), tc.data, 0644); err != nil {
			t.Fatal(err)
		}
		text, img, err := tools.ExecuteImage(context.Background(), readImageCall(tc.name))
		if err != nil {
			t.Fatalf("%s: ExecuteImage failed: %v", tc.name, err)
		}
		if !strings.Contains(text, tc.mime) {
			t.Fatalf("%s: text %q missing mime %q", tc.name, text, tc.mime)
		}
		wantPrefix := "data:" + tc.mime + ";base64," + base64.StdEncoding.EncodeToString(tc.data)
		if img.URL != wantPrefix {
			t.Fatalf("%s: img.URL = %q, want %q", tc.name, img.URL, wantPrefix)
		}
	}
}

func TestReadImageReadRootsAndErrors(t *testing.T) {
	dir := t.TempDir()
	extraRoot := t.TempDir()
	outside := t.TempDir()

	if err := os.WriteFile(filepath.Join(extraRoot, "ok.png"), samplePNG, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.png"), samplePNG, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "text.txt"), []byte("hello world"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.png"), append(append([]byte{}, samplePNG...), make([]byte, maxImageFileBytes)...), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo.png"), 0644); err != nil {
		t.Fatal(err)
	}

	tools := &Tools{Cwd: dir, ReadRoots: []string{extraRoot}}

	if _, img, err := tools.ExecuteImage(context.Background(), readImageCall(filepath.Join(extraRoot, "ok.png"))); err != nil || img.URL == "" {
		t.Fatalf("expected ReadRoots image to succeed, got err=%v", err)
	}

	for _, bad := range []string{
		filepath.Join(outside, "secret.png"),
		"../secret.png",
		"bad.svg",
		"text.txt",
		"huge.png",
		"subdir",
		"fifo.png",
		"missing.png",
	} {
		if _, _, err := tools.ExecuteImage(context.Background(), readImageCall(bad)); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestReadImageDisabledWhenModelUnsupported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), samplePNG, 0644); err != nil {
		t.Fatal(err)
	}
	tools := &Tools{Cwd: dir, DisableReadImage: true}
	for _, def := range tools.Definitions() {
		if def.Name == "read_image" {
			t.Fatal("read_image should be hidden when DisableReadImage is true")
		}
	}
	if _, _, err := tools.ExecuteImage(context.Background(), readImageCall("a.png")); err == nil || !strings.Contains(err.Error(), "does not accept image input") {
		t.Fatalf("expected unsupported model error, got %v", err)
	}
}

func TestReadImageNeedsNoApproval(t *testing.T) {
	tools := &Tools{Cwd: t.TempDir()}
	if tools.NeedsApproval(domain.ModelToolCall{Name: "read_image"}) {
		t.Fatal("read_image must not require approval")
	}
}
