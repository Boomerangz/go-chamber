package domain

import (
	"errors"
	"testing"
	"time"
)

func TestCronTaskSchedule(t *testing.T) {
	for _, tc := range []struct {
		name, cron, zone, after, want string
	}{
		{"ranges, lists and steps", "5,15-45/15 9-10 * DEC MON-FRI", "Europe/Paris", "2026-12-02T08:15:00Z", "2026-12-02T08:30:00Z"},
		{"either calendar field", "0 9 13 * FRI", "UTC", "2026-12-03T00:00:00Z", "2026-12-04T09:00:00Z"},
		{"either calendar field by date", "0 9 13 * FRI", "UTC", "2026-12-12T00:00:00Z", "2026-12-13T09:00:00Z"},
		{"numeric Sunday", "0 9 * * 7", "UTC", "2026-12-05T00:00:00Z", "2026-12-06T09:00:00Z"},
		{"non-leap century", "0 9 29 FEB *", "UTC", "2096-03-01T00:00:00Z", "2104-02-29T09:00:00Z"},
		{"skipped hour moves to the landing hour", "30 2 * * *", "America/New_York", "2026-03-07T12:00:00Z", "2026-03-08T07:30:00Z"},
		{"gap crossed on the first candidate", "0,30 2 * * *", "America/New_York", "2026-03-08T06:59:59Z", "2026-03-08T07:00:00Z"},
		{"gap landing can match the requested hour", "30 2,3 * * *", "America/New_York", "2026-03-08T06:55:00Z", "2026-03-08T07:30:00Z"},
		{"gap still respects the weekday", "0 2 * * MON", "America/New_York", "2026-03-08T06:55:00Z", "2026-03-09T06:00:00Z"},
		{"search already after gap", "30 2 * * *", "America/New_York", "2026-03-08T07:15:00Z", "2026-03-09T06:30:00Z"},
		{"restricted hour is not repeated", "30 1 * * *", "America/New_York", "2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"},
		{"later match in first hour is kept", "0,15,30,45 1 * * *", "America/New_York", "2026-11-01T05:30:00Z", "2026-11-01T05:45:00Z"},
		{"following hour still runs after fold", "0,30 1,2 * * *", "America/New_York", "2026-11-01T05:30:00Z", "2026-11-01T07:00:00Z"},
		{"hourly schedule continues through fold", "30 * * * *", "America/New_York", "2026-11-01T05:30:00Z", "2026-11-01T06:30:00Z"},
		{"search already in second hour", "30 1 * * *", "America/New_York", "2026-11-01T06:15:00Z", "2026-11-01T06:30:00Z"},
		{"restricted half-hour fold", "45 1 * * *", "Australia/Lord_Howe", "2026-04-04T14:45:00Z", "2026-04-05T15:15:00Z"},
		{"valid time at half-hour gap landing", "45 2 * * *", "Australia/Lord_Howe", "2026-10-03T13:00:00Z", "2026-10-03T15:45:00Z"},
		{"two-hour gap shares the landing hour", "30 1,2,3 * * *", "Antarctica/Troll", "2026-03-29T00:00:00Z", "2026-03-29T01:30:00Z"},
		{"two-hour fold can return a repeated slot", "30 2 * * *", "Antarctica/Troll", "2026-10-25T00:55:00Z", "2026-10-25T02:30:00Z"},
		{"date line gap does not reschedule the skipped date", "0 9 * * FRI", "Pacific/Apia", "2011-12-29T17:00:00Z", "2012-01-05T19:00:00Z"},
		{"six fields", "17,43 0 9 * * *", "Europe/Paris", "2026-12-03T08:00:17Z", "2026-12-03T08:00:43Z"},
		{"shorthand", "9 * * *", "UTC", "2026-12-03T08:00:00Z", "2026-12-03T09:00:00Z"},
		{"preset weekdays", "@weekdays", "UTC", "2026-12-04T23:00:00Z", "2026-12-07T00:00:00Z"},
		{"preset annually", "@annually", "UTC", "2026-12-04T23:00:00Z", "2027-01-01T00:00:00Z"},
		{"preset secondly", "@secondly", "UTC", "2026-12-04T23:00:00.3Z", "2026-12-04T23:00:01Z"},
		{"last calendar day", "0 9 L FEB ?", "UTC", "2028-02-10T08:00:00Z", "2028-02-29T09:00:00Z"},
		{"last calendar day in list", "0 9 15,L * *", "UTC", "2026-12-15T10:00:00Z", "2026-12-31T09:00:00Z"},
		{"last or ordinary weekday", "0 9 ? * MON,FRIL", "UTC", "2026-12-23T12:00:00Z", "2026-12-25T09:00:00Z"},
		{"nth weekday", "0 9 ? * FRI#5", "UTC", "2026-12-23T12:00:00Z", "2027-01-29T09:00:00Z"},
		{"question mark with step", "?/15 9 * * *", "UTC", "2026-12-03T09:15:00Z", "2026-12-03T09:30:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after, err := time.Parse(time.RFC3339, tc.after)
			if err != nil {
				t.Fatal(err)
			}
			next, err := (TaskSchedule{Kind: "cron", Cron: tc.cron, Timezone: tc.zone}).Next(after)
			if err != nil || next.Format(time.RFC3339) != tc.want {
				t.Fatalf("next = %s, %v, want %s", next, err, tc.want)
			}
		})
	}
}

func TestCronTaskScheduleRejectsInvalidOrImpossibleExpressions(t *testing.T) {
	for _, expression := range []string{"", "* * * * * * *", "60 * * * *", "*/0 * * * *", "0 * * OCT-ABC *", "0 * * * 5-2", "0,,15 * * * *", "0 9 30 FEB *", "0 9 * * MON#6", "0 9 * * MON,TUE#2", "H(40-20) * * * *", "H/0 * * * *"} {
		t.Run(expression, func(t *testing.T) {
			_, err := (TaskSchedule{Kind: "cron", Cron: expression, Timezone: "UTC"}).Next(time.Now())
			if !errors.Is(err, ErrInvalidTaskSchedule) {
				t.Fatalf("err = %v, want %v", err, ErrInvalidTaskSchedule)
			}
		})
	}
}

func TestCronTaskScheduleKeepsItsHashedPhaseAcrossRuns(t *testing.T) {
	after := time.Date(2026, 12, 3, 8, 59, 59, 0, time.UTC)
	schedule := TaskSchedule{Kind: "cron", Cron: "H(10-40)/15 9 * * *", Timezone: "UTC"}
	first, err := schedule.Next(after)
	if err != nil || first.Hour() != 9 || first.Minute() < 10 || first.Minute() > 25 {
		t.Fatalf("first hashed occurrence = %s, %v", first, err)
	}
	second, err := schedule.Next(first)
	if err != nil || second.Sub(first) != 15*time.Minute {
		t.Fatalf("second hashed occurrence = %s, %v, first = %s", second, err, first)
	}
	tomorrow, err := schedule.Next(first.Add(20 * time.Hour))
	if err != nil || !tomorrow.Equal(first.AddDate(0, 0, 1)) {
		t.Fatalf("next day changed the hashed phase: %s, %v, first = %s", tomorrow, err, first)
	}
}

func TestTaskScheduleMatchesTheLocalWeekdayAndMultipleTimes(t *testing.T) {
	schedule := TaskSchedule{Kind: "weekly", Timezone: "Europe/Paris", Days: []int{int(time.Wednesday)}, Times: []string{"17:30", "09:00"}}
	after := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	next, err := schedule.Next(after)
	want := time.Date(2026, 12, 2, 16, 30, 0, 0, time.UTC)
	if err != nil || !next.Equal(want) {
		t.Fatalf("next = %s, %v, want %s", next, err, want)
	}
	next, err = schedule.Next(next)
	want = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	if err != nil || !next.Equal(want) {
		t.Fatalf("next = %s, %v, want %s", next, err, want)
	}
}

func TestTaskScheduleSkipsMissingLocalTimeAndRunsOnceOnlyOnce(t *testing.T) {
	after := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	next, err := (TaskSchedule{Kind: "daily", Timezone: "America/New_York", Times: []string{"02:30"}}).Next(after)
	want := time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)
	if err != nil || !next.Equal(want) {
		t.Fatalf("next = %s, %v, want %s", next, err, want)
	}
	schedule := TaskSchedule{Kind: "once", At: want}
	before, err := schedule.Next(after)
	if err != nil || !before.Equal(want) {
		t.Fatalf("once = %s, %v", before, err)
	}
	if later, err := schedule.Next(want); err != nil || !later.IsZero() {
		t.Fatalf("once repeated at %s, %v", later, err)
	}
}
