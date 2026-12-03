package fsys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCopySessionImagesRetainsOrderAndSurvivesSourceRemoval(t *testing.T) {
	ctx := context.Background()
	files := SessionFiles{Root: t.TempDir()}
	source := filepath.Join(files.Root, "images", "source")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	first, second := "00000000000000000000000000000001.png", "00000000000000000000000000000002.jpg"
	want := map[string]string{first: "first upload", second: "second upload"}
	for id, data := range want {
		if err := os.WriteFile(filepath.Join(source, id), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	order := []string{second, first, second}
	images, err := files.CopyImages(ctx, "source", "reviewer", order)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.EraseSession(ctx, "source"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, image := range images {
		got = append(got, image.ID)
		data, err := os.ReadFile(image.Path)
		if err != nil || string(data) != want[image.ID] || filepath.Dir(image.Path) == source {
			t.Fatalf("copied image %+v, data %q, error %v", image, data, err)
		}
	}
	if !reflect.DeepEqual(got, order) || images[0].MimeType != "image/jpeg" {
		t.Fatalf("copied images %+v", images)
	}
}

func TestCopySessionImagesRejectsTraversalAndRollsBackMissingFiles(t *testing.T) {
	ctx := context.Background()
	files := SessionFiles{Root: t.TempDir()}
	id := "00000000000000000000000000000001.png"
	source := filepath.Join(files.Root, "images", "source")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, id), []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{
		{id, "../" + id},
		{id, "00000000000000000000000000000002.png"},
	} {
		if _, err := files.CopyImages(ctx, "source", "reviewer", ids); err == nil {
			t.Fatalf("copied invalid images %v", ids)
		}
		if _, err := os.Stat(filepath.Join(files.Root, "images", "reviewer", id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial copy remains with error %v", err)
		}
	}
}
