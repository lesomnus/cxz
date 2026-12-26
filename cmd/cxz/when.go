package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A month is the window the search walks back through, because that is the unit
// a person asks in: what did we say about this recently, and then -- if it was
// not there -- the month before that.
const searchWindow = 30 * 24 * time.Hour

// parseWhen accepts the three ways a person says when: an instant, a day, or
// how long ago.
func parseWhen(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t.UTC(), nil
	}
	if d, err := parseSpan(strings.TrimSuffix(v, " ago")); err == nil {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("expected RFC3339, YYYY-MM-DD, or a duration such as 90d ago")
}

// parseSpan is time.ParseDuration plus the units a month-at-a-time search is
// actually asked in. Go stops at hours; nobody asks for 720h.
func parseSpan(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if n, ok := spanUnit(v, "d"); ok {
		return time.Duration(n) * 24 * time.Hour, nil
	}
	if n, ok := spanUnit(v, "w"); ok {
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	}
	if n, ok := spanUnit(v, "mo"); ok {
		return time.Duration(n) * searchWindow, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("expected a duration such as 36h, 14d, 2w or 3mo")
	}
	if d <= 0 {
		return 0, fmt.Errorf("a span must be positive")
	}
	return d, nil
}

func spanUnit(v, unit string) (int, bool) {
	if !strings.HasSuffix(v, unit) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(v, unit))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
