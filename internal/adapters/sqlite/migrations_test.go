package sqlite

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// The schema version counts the files applied in name order, so each file
// takes the next number: two with one number (from branches merged side by
// side) leave their order to the rest of the name, and a third branch's file
// can land between them.
func TestMigrationsAreNumberedInSequence(t *testing.T) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	for i, name := range names {
		want := fmt.Sprintf("migrations/%04d_", i+1)
		if !strings.HasPrefix(name, want) {
			t.Fatalf("migration %d is %s, want a name starting %s", i+1, name, want)
		}
	}
}
