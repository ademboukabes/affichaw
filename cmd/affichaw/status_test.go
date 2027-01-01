package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ademboukabes/affichaw/internal/store"
)

func TestRelative(t *testing.T) {
	now := time.Date(2027, 1, 1, 14, 35, 0, 0, time.Local)
	cases := map[time.Duration]string{
		-10 * time.Second: "just now",
		-3 * time.Minute:  "3 min ago",
		12 * time.Minute:  "in 12 min",
		-5 * time.Hour:    "5 h ago",
		-72 * time.Hour:   "3 days ago",
	}
	for d, want := range cases {
		if got := relative(now.Add(d), now); got != want {
			t.Errorf("relative(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestRenderStatus(t *testing.T) {
	now := time.Date(2027, 1, 2, 14, 35, 0, 0, time.Local)
	cfg := store.Config{StudentID: "202300000000", IntervalMinutes: 15}
	st := store.State{
		Snapshot: map[string]string{"exam|Algo": "12", "cc|Algo": "14"},
		Status: store.Status{
			LastCheck: now.Add(-3 * time.Minute),
			NextCheck: now.Add(12 * time.Minute),
			LastNew:   []string{"Algo - Exam"},
			LastNewAt: time.Date(2027, 1, 1, 18, 5, 0, 0, time.Local),
		},
	}
	var b strings.Builder
	renderStatus(&b, cfg, st, "running (launchd, PID 42)", "desktop + ntfy", now)
	out := b.String()
	for _, want := range []string{
		"running (launchd, PID 42)",
		"14:32 (3 min ago), OK",
		"around 14:47 (in 12 min)",
		"Grades seen    2",
		"Algo - Exam (yesterday 18:05)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	// A next check far in the past means the watcher is not running.
	st.Status.NextCheck = now.Add(-2 * time.Hour)
	b.Reset()
	renderStatus(&b, cfg, st, "not installed", "desktop", now)
	if !strings.Contains(b.String(), "probably not running") {
		t.Errorf("overdue check not reported:\n%s", b.String())
	}
}
