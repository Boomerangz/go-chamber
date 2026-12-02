package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A long read (a full history, a search) must not hold up the append every
// published event makes.
func TestAHeldReadDoesNotBlockAppend(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	log := s.Events()
	if err := log.Append(ctx, domain.Event{SessionID: "a", Seq: 1, Type: domain.EventTurnStarted}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // read only
	rows, err := tx.QueryContext(ctx, `SELECT body FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	rows.Next() // the read is in progress

	done := make(chan error, 1)
	go func() { done <- log.Append(ctx, domain.Event{SessionID: "a", Seq: 2, Type: domain.EventTurnStarted}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("append waited for a read to finish")
	}
	// The reader sees what was appended once its snapshot is over.
	_ = rows.Close()
	_ = tx.Rollback()
	events, err := log.History(ctx, "a", 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("history = %v, err %v", events, err)
	}
}

func TestTheReaderCannotWrite(t *testing.T) {
	s := openTest(t)
	_, err := s.reader().Exec(`DELETE FROM events`)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "readonly") {
		t.Fatalf("err = %v, want read-only", err)
	}
}

// Two appends with one seq mean two writers numbering one session: the
// second event must not vanish silently.
func TestAppendRefusesATakenSeq(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	log := s.Events()
	if err := log.Append(ctx, domain.Event{SessionID: "a", Seq: 1, Type: domain.EventTurnStarted}); err != nil {
		t.Fatal(err)
	}
	err := log.Append(ctx, domain.Event{SessionID: "a", Seq: 1, Type: domain.EventTurnEnded})
	if err == nil || !strings.Contains(err.Error(), "seq 1") {
		t.Fatalf("err = %v, want seq taken", err)
	}
}
