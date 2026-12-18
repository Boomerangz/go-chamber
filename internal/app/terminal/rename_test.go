package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestRenameTerminal(t *testing.T) {
	f := newTermFixture(t)
	term, err := f.terms.Open(context.Background(), OpenTerminal{Cwd: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.terms.Rename(term.ID, " logs ")
	if err != nil || got.Title != "logs" {
		t.Fatalf("rename = %+v, %v", got, err)
	}
	if listed, _ := f.terms.Get(term.ID); listed.Title != "logs" {
		t.Fatalf("get title %q", listed.Title)
	}
	if got, _ := f.terms.Rename(term.ID, ""); got.Title != "app" {
		t.Fatalf("blank rename should restore the folder name, got %q", got.Title)
	}
	if _, err := f.terms.Rename(term.ID, strings.Repeat("x", 201)); !errors.Is(err, app.ErrTitleTooLong) {
		t.Fatalf("long title err = %v", err)
	}
	if _, err := f.terms.Rename("nope", "x"); !errors.Is(err, ErrTerminalNotFound) {
		t.Fatalf("missing terminal err = %v", err)
	}
}
