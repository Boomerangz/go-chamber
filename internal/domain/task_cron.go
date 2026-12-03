package domain

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"time"
)

type cronField struct {
	min, max int
	names    []string
}

type cronValues uint64

func (v cronValues) has(value int) bool { return v&(1<<value) != 0 }

type cronSchedule struct {
	seconds, minutes, hours, days, months, weekdays cronValues
	lastWeekdays                                    cronValues
	anyDay, anyWeekday, lastDay                     bool
	nthWeekday                                      int
}

var cronAliases = map[string]string{
	"@annually": "0 0 0 1 1 *",
	"@yearly":   "0 0 0 1 1 *",
	"@monthly":  "0 0 0 1 * *",
	"@weekly":   "0 0 0 * * 0",
	"@daily":    "0 0 0 * * *",
	"@hourly":   "0 0 * * * *",
	"@minutely": "0 * * * * *",
	"@secondly": "* * * * * *",
	"@weekdays": "0 0 0 * * MON-FRI",
	"@weekends": "0 0 0 * * SUN,SAT",
}

func nextCron(expression, seed string, after time.Time) (time.Time, error) {
	schedule, err := parseCron(expression, seed)
	if err != nil {
		return time.Time{}, err
	}
	if next := schedule.next(after); !next.IsZero() {
		return next, nil
	}
	return time.Time{}, fmt.Errorf("%w: cron has no upcoming occurrence", ErrInvalidTaskSchedule)
}

func parseCron(expression, seed string) (cronSchedule, error) {
	if len(expression) > 1024 {
		return cronSchedule{}, fmt.Errorf("%w: cron expression exceeds 1024 bytes", ErrInvalidTaskSchedule)
	}
	expression = strings.TrimSpace(expression)
	if expanded, ok := cronAliases[expression]; ok {
		expression = expanded
	}
	atoms := strings.Fields(expression)
	fields := [6]string{"0", "*", "*", "*", "*", "*"}
	if len(atoms) == 0 || len(atoms) > len(fields) {
		return cronSchedule{}, fmt.Errorf("%w: cron needs an expression with up to six fields", ErrInvalidTaskSchedule)
	}
	copy(fields[len(fields)-len(atoms):], atoms)
	schedule := cronSchedule{anyDay: cronWildcard(fields[3]), anyWeekday: cronWildcard(fields[5])}
	digest := sha256.Sum256([]byte(seed + "\x00" + strings.Join(fields[:], " ")))
	for i, field := range []struct {
		name string
		cronField
		target *cronValues
	}{
		{"second", cronField{min: 0, max: 59}, &schedule.seconds},
		{"minute", cronField{min: 0, max: 59}, &schedule.minutes},
		{"hour", cronField{min: 0, max: 23}, &schedule.hours},
		{"day of month", cronField{min: 1, max: 31}, &schedule.days},
		{"month", cronField{min: 1, max: 12, names: strings.Fields("JAN FEB MAR APR MAY JUN JUL AUG SEP OCT NOV DEC")}, &schedule.months},
		{"day of week", cronField{min: 0, max: 7, names: strings.Fields("SUN MON TUE WED THU FRI SAT")}, &schedule.weekdays},
	} {
		hash := uint64(binary.LittleEndian.Uint32(digest[i*4:]))
		values, ok := schedule.parseField(field.cronField, field.name, fields[i], hash)
		if !ok {
			return cronSchedule{}, fmt.Errorf("%w: invalid cron %s %q", ErrInvalidTaskSchedule, field.name, fields[i])
		}
		*field.target = values
	}
	if schedule.weekdays.has(7) {
		schedule.weekdays |= 1 // Sunday can be written as 0 or 7.
	}
	return schedule, nil
}

func cronWildcard(raw string) bool { return raw == "*" || raw == "?" }

func (s *cronSchedule) parseField(field cronField, name, raw string, hash uint64) (cronValues, bool) {
	if name == "day of week" {
		if span, index, present := strings.Cut(raw, "#"); present {
			nth, err := strconv.Atoi(index)
			if err != nil || nth < 1 || nth > 5 || strings.ContainsAny(span, ",-/L") {
				return 0, false
			}
			s.nthWeekday, raw = nth, span
		}
	}
	var values cronValues
	for entry := range strings.SplitSeq(raw, ",") {
		if name == "day of month" && entry == "L" {
			s.lastDay = true
			continue
		}
		if weekday, last := strings.CutSuffix(entry, "L"); name == "day of week" && last {
			day, ok := field.value(weekday)
			if !ok {
				return 0, false
			}
			s.lastWeekdays |= 1 << (day % 7)
			continue
		}
		mask, ok := field.parseEntry(entry, hash)
		if !ok {
			return 0, false
		}
		values |= mask
	}
	return values, true
}

func (f cronField) parseEntry(entry string, hash uint64) (cronValues, bool) {
	span, stride, stepped := strings.Cut(entry, "/")
	step := 1
	if stepped {
		var err error
		step, err = strconv.Atoi(stride)
		if err != nil || step < 1 || stride[0] == '+' {
			return 0, false
		}
	}
	start, end, ok := f.bounds(span, stepped)
	if hashRange, hashed := strings.CutPrefix(span, "H"); hashed {
		start, end, ok = f.hashedBounds(hashRange, step, stepped, hash)
	}
	if !ok {
		return 0, false
	}
	var values cronValues
	for value := start; ; value += step {
		values |= 1 << value
		if step > end-value {
			break
		}
	}
	return values, true
}

func (f cronField) hashedBounds(span string, step int, stepped bool, hash uint64) (int, int, bool) {
	minimum, maximum := f.min, f.max
	if span != "" {
		lower, upper, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(span, "("), ")"), "-")
		if !ok || !strings.HasPrefix(span, "(") || !strings.HasSuffix(span, ")") {
			return 0, 0, false
		}
		low, lowErr := strconv.Atoi(lower)
		high, highErr := strconv.Atoi(upper)
		if lowErr != nil || highErr != nil || high < low || high < f.min || low > f.max {
			return 0, 0, false
		}
		minimum, maximum = max(f.min, low), min(f.max, high)
	}
	width := maximum - minimum + 1
	if stepped && step <= width {
		phase := int(hash % uint64(step))
		first := minimum + (phase-minimum%step+step)%step
		return first, maximum, true
	}
	selected := minimum + int(hash%uint64(width))
	return selected, selected, true
}

func (f cronField) bounds(span string, stepped bool) (int, int, bool) {
	if cronWildcard(span) {
		return f.min, f.max, true
	}
	first, last, ranged := strings.Cut(span, "-")
	start, ok := f.value(first)
	if !ok {
		return 0, 0, false
	}
	if ranged {
		end, ok := f.value(last)
		return start, end, ok && end >= start
	}
	if stepped {
		return start, f.max, true
	}
	return start, start, true
}

func (f cronField) value(raw string) (int, bool) {
	if idx := slices.Index(f.names, strings.ToUpper(raw)); idx >= 0 {
		return f.min + idx, true
	}
	value, err := strconv.Atoi(raw)
	return value, err == nil && raw[0] != '+' && value >= f.min && value <= f.max
}

func (s cronSchedule) matchesDate(date time.Time) bool {
	if !s.months.has(int(date.Month())) {
		return false
	}
	day := s.days.has(date.Day()) || (s.lastDay && date.AddDate(0, 0, 1).Month() != date.Month())
	weekday := s.weekdays.has(int(date.Weekday())) && (s.nthWeekday == 0 || (date.Day()-1)/7+1 == s.nthWeekday)
	weekday = weekday || (s.lastWeekdays.has(int(date.Weekday())) && date.AddDate(0, 0, 7).Month() != date.Month())
	if s.anyDay || s.anyWeekday {
		return day && weekday
	}
	return day || weekday
}

func (s cronSchedule) next(after time.Time) time.Time {
	loc := after.Location()
	start := after.UTC().Truncate(time.Second).Add(time.Second)
	limit := start.AddDate(400, 0, 0) // The Gregorian calendar repeats every 400 years.
	for start.Before(limit) {
		local := start.In(loc)
		_, offset := local.Zone()
		zoneStart, end := local.ZoneBounds()
		if end.IsZero() || end.After(limit) {
			end = limit
		}
		if !end.After(start) {
			// Go can end a timezone's extrapolated year after 365 days in a leap year.
			end = time.Date(start.Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)
		}
		shift := time.Duration(offset) * time.Second
		wallStart, wallEnd := start.Add(shift), end.UTC().Add(shift)
		// Apply a clock change only when the search crosses the transition. A
		// search that starts inside a repeated hour can still find its remaining slots.
		const allHours cronValues = (1 << 24) - 1
		if start.Equal(zoneStart) && s.hours != allHours {
			_, oldOffset := start.Add(-time.Nanosecond).In(loc).Zone()
			jump := time.Duration(offset-oldOffset) * time.Second
			switch {
			case jump < 0 && jump >= -time.Hour:
				wallStart = wallStart.Add(-jump)
			case jump > 0 && jump < 24*time.Hour:
				if next := s.nextAfterGap(wallStart, wallEnd, jump); !next.IsZero() {
					return next.Add(-shift)
				}
			}
		}
		if next := s.nextWallTime(wallStart, wallEnd); !next.IsZero() {
			return next.Add(-shift)
		}
		start = end.UTC()
	}
	return time.Time{}
}

func (s cronSchedule) nextAfterGap(landing, end time.Time, jump time.Duration) time.Time {
	startOfGap := landing.Add(-jump)
	firstWholeHour := startOfGap.Truncate(time.Hour)
	if firstWholeHour.Before(startOfGap) {
		firstWholeHour = firstWholeHour.Add(time.Hour)
	}
	for hour := firstWholeHour; !hour.Add(time.Hour).After(landing); hour = hour.Add(time.Hour) {
		if s.hours.has(hour.Hour()) {
			// Multiple skipped hours share the first real hour. Matching the
			// landing hour once also coalesces an explicitly scheduled slot there.
			s.hours = 1 << landing.Hour()
			limit := landing.Truncate(time.Hour).Add(time.Hour)
			if end.After(limit) {
				end = limit
			}
			return s.nextWallTime(landing, end)
		}
	}
	return time.Time{}
}

func (s cronSchedule) nextWallTime(start, end time.Time) time.Time {
	for date := start.Truncate(24 * time.Hour); date.Before(end); date = date.AddDate(0, 0, 1) {
		if !s.matchesDate(date) {
			continue
		}
		for hours := s.hours; hours != 0; hours &= hours - 1 {
			hour := date.Add(time.Duration(bits.TrailingZeros64(uint64(hours))) * time.Hour)
			for minutes := s.minutes; minutes != 0; minutes &= minutes - 1 {
				minute := hour.Add(time.Duration(bits.TrailingZeros64(uint64(minutes))) * time.Minute)
				if minute.After(end) {
					return time.Time{}
				}
				offset := max(0, start.Sub(minute)/time.Second)
				if seconds := s.seconds & (^cronValues(0) << offset); seconds != 0 {
					candidate := minute.Add(time.Duration(bits.TrailingZeros64(uint64(seconds))) * time.Second)
					if candidate.Before(end) {
						return candidate
					}
				}
			}
		}
	}
	return time.Time{}
}
