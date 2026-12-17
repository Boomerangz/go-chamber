package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type JobStatus string

const (
	JobRunning   JobStatus = "running"
	JobStopping  JobStatus = "stopping"
	JobCompleted JobStatus = "completed"
	JobKilled    JobStatus = "killed"
	JobFailed    JobStatus = "failed"
)

type Job struct {
	ID           string    `json:"id"`
	Kind         string    `json:"kind"`
	Label        string    `json:"label"`
	Status       JobStatus `json:"status"`
	Detail       string    `json:"detail,omitempty"`
	ExitCode     *int      `json:"exitCode,omitempty"`
	StartedAt    time.Time `json:"startedAt"`
	FinishedAt   time.Time `json:"finishedAt,omitempty"`
	OutputBytes  int       `json:"outputBytes,omitempty"`
	DroppedBytes int       `json:"droppedBytes,omitempty"`
}

func (j Job) Terminal() bool {
	return j.Status == JobCompleted || j.Status == JobKilled || j.Status == JobFailed
}

func (j Job) Valid() error {
	if strings.TrimSpace(j.ID) == "" {
		return errors.New("job id is required")
	}
	if strings.TrimSpace(j.Kind) == "" {
		return errors.New("job kind is required")
	}
	if strings.TrimSpace(j.Label) == "" {
		return errors.New("job label is required")
	}
	switch j.Status {
	case JobRunning, JobStopping, JobCompleted, JobKilled, JobFailed:
		return nil
	default:
		return fmt.Errorf("invalid job status %q", j.Status)
	}
}
