package app

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type eraserFunc func(ctx context.Context, id domain.SessionID) error

func (f eraserFunc) EraseSession(ctx context.Context, id domain.SessionID) error { return f(ctx, id) }

func TestErasersRunInOrderAndStopAtTheFirstFailure(t *testing.T) {
	var calls []string
	step := func(name string, err error) SessionEraser {
		return eraserFunc(func(_ context.Context, id domain.SessionID) error {
			calls = append(calls, name+":"+string(id))
			return err
		})
	}
	if err := (Erasers{step("files", nil), step("record", nil)}).EraseSession(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "files:s" || calls[1] != "record:s" {
		t.Fatalf("calls = %q", calls)
	}
	calls = nil
	boom := errors.New("boom")
	if err := (Erasers{step("files", boom), step("record", nil)}).EraseSession(context.Background(), "s"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("went on after a failure: %q", calls)
	}
}
