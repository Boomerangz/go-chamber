package multirun

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeOfficeCopier struct {
	copied [][]string
	err    error
}

func (f *fakeOfficeCopier) CopyOfficeAttachments(_ context.Context, _, _ domain.SessionID, ids []string) error {
	f.copied = append(f.copied, append([]string(nil), ids...))
	return f.err
}

func TestMultiRunOfficeAttachmentsCopy(t *testing.T) {
	ctx := context.Background()
	copier := &fakeOfficeCopier{}
	mr := NewMultiRuns(ctx, &multiRunMemory{groups: map[string]MultiRun{}}, nil, nil, nil, nil, nil).
		WithOfficeAttachments(copier)

	markerID := strings.Repeat("a", 32) + ".docx"
	encodedName := base64.StdEncoding.EncodeToString([]byte("spec.docx"))
	prompt := "Review @office(" + markerID + "," + encodedName + ")"

	group := MultiRun{ID: "g1", OfficeSource: "src"}
	if err := mr.copyMultiRunOffice(group, "dst", "no markers"); err != nil {
		t.Fatalf("no markers: %v", err)
	}
	if len(copier.copied) != 0 {
		t.Fatalf("copied unexpectedly: %v", copier.copied)
	}
	if err := mr.copyMultiRunOffice(group, "dst", prompt); err != nil {
		t.Fatalf("with marker: %v", err)
	}
	if len(copier.copied) != 1 || len(copier.copied[0]) != 1 || copier.copied[0][0] != markerID {
		t.Fatalf("copied = %v, want [[%s]]", copier.copied, markerID)
	}
	copier.err = errors.New("copy failed")
	if err := mr.copyMultiRunOffice(group, "dst", prompt); err == nil {
		t.Fatal("expected copy error")
	}
	// Empty sources error.
	if err := mr.copyMultiRunOffice(MultiRun{ID: "g1"}, "dst", prompt); err == nil {
		t.Fatal("expected error when no source session exists")
	}
	// Nil office copier returns error when office attachments are referenced.
	mrNoCopier := NewMultiRuns(ctx, &multiRunMemory{groups: map[string]MultiRun{}}, nil, nil, nil, nil, nil)
	if err := mrNoCopier.copyMultiRunOffice(group, "dst", prompt); err == nil {
		t.Fatal("expected error when office copier is nil")
	}
}
