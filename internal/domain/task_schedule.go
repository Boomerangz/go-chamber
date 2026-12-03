package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var ErrInvalidTaskSchedule = errors.New("invalid task schedule")

type TaskSchedule struct {
	Kind     string    `json:"kind"`
	At       time.Time `json:"at,omitzero"`
	Timezone string    `json:"timezone,omitempty"`
	Times    []string  `json:"times,omitempty"`
	Days     []int     `json:"days,omitempty"` // Sunday is 0.
	Cron     string    `json:"cron,omitempty"`
}

// Next returns the first occurrence strictly after the given instant. A
// nonexistent wall time on a spring transition day is skipped.
func (s TaskSchedule) Next(after time.Time) (time.Time, error) {
	return s.NextSeeded(after, "")
}

// NextSeeded keeps hashed cron fields stable for the same task.
func (s TaskSchedule) NextSeeded(after time.Time, seed string) (time.Time, error) {
	if s.Kind == "once" {
		if s.At.IsZero() {
			return time.Time{}, fmt.Errorf("%w: choose a date and time", ErrInvalidTaskSchedule)
		}
		if s.At.After(after) {
			return s.At.UTC(), nil
		}
		return time.Time{}, nil
	}
	if s.Kind != "daily" && s.Kind != "weekly" && s.Kind != "cron" {
		return time.Time{}, fmt.Errorf("%w: unknown recurrence %q", ErrInvalidTaskSchedule, s.Kind)
	}
	loc := time.Local
	if zone := strings.TrimSpace(s.Timezone); zone != "" {
		var err error
		loc, err = time.LoadLocation(zone)
		if err != nil {
			return time.Time{}, fmt.Errorf("%w: unknown time zone %q", ErrInvalidTaskSchedule, zone)
		}
	}
	if s.Kind == "cron" {
		return nextCron(s.Cron, seed, after.In(loc))
	}
	if len(s.Times) == 0 || len(s.Times) > 24 {
		return time.Time{}, fmt.Errorf("%w: choose between one and 24 local times", ErrInvalidTaskSchedule)
	}
	minutes := make([]int, 0, len(s.Times))
	for _, value := range s.Times {
		clock, err := time.Parse("15:04", value)
		if err != nil || clock.Format("15:04") != value {
			return time.Time{}, fmt.Errorf("%w: invalid local time %q", ErrInvalidTaskSchedule, value)
		}
		minutes = append(minutes, clock.Hour()*60+clock.Minute())
	}
	slices.Sort(minutes)
	if s.Kind == "weekly" {
		if len(s.Days) == 0 || len(s.Days) > 7 {
			return time.Time{}, fmt.Errorf("%w: choose weekdays", ErrInvalidTaskSchedule)
		}
		for _, day := range s.Days {
			if day < 0 || day > 6 {
				return time.Time{}, fmt.Errorf("%w: invalid weekday %d", ErrInvalidTaskSchedule, day)
			}
		}
	}
	y, m, d := after.In(loc).Date()
	date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	// Two weeks cover a skipped day even if a weekly task has only one slot.
	for i := 0; i <= 14; i++ {
		day := date.AddDate(0, 0, i)
		if s.Kind == "weekly" && !slices.Contains(s.Days, int(day.Weekday())) {
			continue
		}
		for _, minute := range minutes {
			next := time.Date(day.Year(), day.Month(), day.Day(), minute/60, minute%60, 0, 0, loc)
			if next.Day() == day.Day() && next.Hour() == minute/60 && next.Minute() == minute%60 && next.After(after) {
				return next.UTC(), nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("%w: no upcoming occurrence", ErrInvalidTaskSchedule)
}
