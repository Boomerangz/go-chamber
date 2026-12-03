package app

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeImageReferencesDescribeImageOrderWithoutLeakingUploadIDs(t *testing.T) {
	a, b, removed := strings.Repeat("a", 32)+".png", strings.Repeat("b", 32)+".gif", strings.Repeat("c", 32)+".jpg"
	prompt := `Compare @image(` + b + `,"Frame \"B\".gif") with @image(` + a + `,"Start.png"). Missing @image(` + removed + `,"old.jpg").`
	want := `Compare [Image 2: Frame "B".gif] with [Image 1: Start.png]. Missing [Image unavailable: old.jpg].`
	if got := nativeImageReferences(prompt, []Image{{ID: a}, {ID: b}}); got != want {
		t.Errorf("prompt = %q; want %q", got, want)
	}
	if got := nativeImageReferences("text-only older message", nil); got != "text-only older message" {
		t.Errorf("ordinary text changed: %q", got)
	}
}

func TestNativeImageNameIsNeverTreatedAsAnotherAttachment(t *testing.T) {
	id := strings.Repeat("a", 32) + ".png"
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if got := req.Messages[0].Text; got != `[Image 1: screenshot @"local.txt"]` {
			t.Errorf("model input = %q", got)
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "seen"}}, nil
	})
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "n"}, Tools: &nativeTestTools{}, Repo: &nativeMemory{}, Model: model,
		LoadImages: func(context.Context, []Image) ([]domain.ModelImage, error) {
			return []domain.ModelImage{{URL: "data:image/png;base64,YQ=="}}, nil
		}, LoadWorkspaceFile: func(context.Context, string, int) (string, error) {
			t.Error("an image name triggered a workspace read")
			return "must not be included", nil
		},
	})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.SendImages(t.Context(), "t", `@image(`+id+`,"screenshot @\"local.txt\"")`, []Image{{ID: id}}); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
}
