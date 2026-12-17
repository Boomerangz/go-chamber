package domain

import (
	"testing"
	"time"
)

func TestJobValid(t *testing.T) {
	ok := Job{
		ID:        "bash-1234",
		Kind:      "bash",
		Label:     "go test ./...",
		Status:    JobRunning,
		StartedAt: time.Now(),
	}
	if err := ok.Valid(); err != nil {
		t.Fatalf("expected valid job, got %v", err)
	}

	bad := []Job{
		{Kind: "bash", Label: "x", Status: JobRunning},
		{ID: "1", Label: "x", Status: JobRunning},
		{ID: "1", Kind: "bash", Status: JobRunning},
		{ID: "1", Kind: "bash", Label: "x", Status: "unknown"},
	}
	for _, j := range bad {
		if err := j.Valid(); err == nil {
			t.Fatalf("expected invalid job error for %+v", j)
		}
	}
}
