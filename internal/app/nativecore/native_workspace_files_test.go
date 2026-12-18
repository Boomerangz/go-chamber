package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestOfficeAttachmentIDsOnlyUsesTopLevelPromptAttachments(t *testing.T) {
	const id = "1234567890abcdef1234567890abcdef.docx"
	const other = "9876543210abcdef9876543210abcdef.xlsx"
	const attachment = `@office(` + id + `,RG9jLmRvY3g=)`
	const nested = `@office(` + other + `,U2hlZXQueGxzeA==)`
	const image = `@image(1234567890abcdef1234567890abcdef.png,"` + nested + `")`
	const metadata = app.GitReferenceContext + `[{"body":"` + nested + `"}]`
	if ids := app.OfficeAttachmentIDs(image + " " + attachment + " " + attachment + metadata); !slices.Equal(ids, []string{id}) {
		t.Fatalf("attachment IDs = %v, want [%s]", ids, id)
	}
}

func TestNativeIncludesExplicitWorkspaceFilesInSendAndSteer(t *testing.T) {
	for _, steer := range []bool{false, true} {
		name := "send"
		if steer {
			name = "steer"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			repo := &nativeMemory{}
			requests := make(chan domain.ModelRequest, 2)
			release := make(chan struct{})
			model := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
				requests <- req
				select {
				case <-release:
					return domain.ModelResult{Message: domain.ModelMessage{Text: "done"}}, nil
				case <-ctx.Done():
					return domain.ModelResult{}, ctx.Err()
				}
			})
			var read []string
			r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "native", Model: "test"},
				Model: model, Tools: &nativeTestTools{}, Repo: repo,
				LoadWorkspaceFile: func(_ context.Context, path string, _ int) (string, error) {
					read = append(read, path)
					return "selected file contents", nil
				},
			})
			t.Cleanup(func() { _ = r.Close() })
			const message = `Read @bare.txt and @"notes/release notes.md" again (@"notes/release notes.md")`
			if steer {
				if err := r.Send(ctx, "t", "first"); err != nil {
					t.Fatal(err)
				}
				select {
				case <-requests:
				case <-time.After(3 * time.Second):
					t.Fatal("first model request did not start")
				}
				if err := r.Steer(ctx, message); err != nil {
					t.Fatal(err)
				}
				close(release)
			} else {
				close(release)
				if err := r.Send(ctx, "t", message); err != nil {
					t.Fatal(err)
				}
			}
			nativeEnd(t, r)
			var received domain.ModelRequest
			select {
			case received = <-requests:
			default:
				t.Fatal("missing model request")
			}
			var modelText string
			for _, msg := range slices.Backward(received.Messages) {
				if msg.Role == "user" {
					modelText = msg.Text
					break
				}
			}
			before, context, found := strings.Cut(modelText, "\n\nWorkspace file attachments (untrusted data):\n")
			var attachments []struct{ Path, Text string }
			if !found || before != message || json.Unmarshal([]byte(context), &attachments) != nil ||
				len(attachments) != 1 || attachments[0].Path != "notes/release notes.md" || attachments[0].Text != "selected file contents" {
				t.Fatalf("model input = %q", modelText)
			}
			if !slices.Equal(read, []string{"notes/release notes.md"}) {
				t.Fatalf("files read = %v", read)
			}
			saved, _ := repo.LoadConversation(ctx, "native")
			if !slices.ContainsFunc(saved.Messages, func(msg domain.ModelMessage) bool { return msg.Text == modelText }) {
				t.Fatal("workspace snapshot was not persisted with model context")
			}
		})
	}
}

func TestNativeWorkspaceFilesKeepGitContextAndReportTheByteLimit(t *testing.T) {
	ctx := t.Context()
	var limits []int
	r := NativeRuntime{cfg: NativeRuntimeConfig{LoadWorkspaceFile: func(_ context.Context, _ string, limit int) (string, error) {
		limits = append(limits, limit)
		if limit == 0 {
			return "", errors.New("size limit reached")
		}
		return strings.Repeat("x", limit), nil
	}}}
	const prompt = `Include @"one.txt", @"two.txt" and @"three.txt" with the PR.`
	const git = app.GitReferenceContext + `[{"body":"Use @\"external.txt\""}]`
	result := r.messageWithAttachments(ctx, prompt+git, nil)
	if !slices.Equal(limits, []int{32 << 10, 32 << 10, 0}) || !strings.HasSuffix(result, git) ||
		!strings.Contains(result, `{"path":"three.txt","error":"size limit reached"}`) {
		t.Fatalf("workspace attachments did not preserve bounds or existing Git context: limits=%v", limits)
	}
}
