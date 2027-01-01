package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ademboukabes/affichaw/internal/service"
	"github.com/ademboukabes/affichaw/internal/setup"
	"github.com/ademboukabes/affichaw/internal/store"
)

func status(out io.Writer) error {
	cfg, err := mustConfig()
	if err != nil {
		return err
	}
	st, err := store.LoadState()
	if err != nil {
		return err
	}
	renderStatus(out, cfg, st, service.Status(), names(setup.Notifiers(cfg)), time.Now())
	return nil
}

// renderStatus prints the status table. It takes every input as a value so
// tests can call it with a fixed clock.
func renderStatus(out io.Writer, cfg store.Config, st store.State, svc, channels string, now time.Time) {
	s := st.Status
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(tw, "  %s\t%s\n", k, v) }

	fmt.Fprintln(tw)
	row("Service", svc)
	row("Student ID", cfg.StudentID)

	switch {
	case s.LastCheck.IsZero():
		row("Last check", "never")
	case s.LastError != "":
		row("Last check", fmt.Sprintf("%s, failed: %s", when(s.LastCheck, now), s.LastError))
	case s.Warning != "":
		row("Last check", when(s.LastCheck, now)+", OK but "+s.Warning)
	default:
		row("Last check", when(s.LastCheck, now)+", OK")
	}

	switch {
	case s.NextCheck.IsZero() && s.LastError != "" && !s.LastCheck.IsZero():
		row("Next check", "when the connection is back, or after a restart")
	case s.NextCheck.IsZero():
		row("Next check", "not scheduled")
	case s.NextCheck.Before(now.Add(-time.Minute)):
		row("Next check", "overdue since "+when(s.NextCheck, now)+" (affichaw is probably not running)")
	default:
		row("Next check", "around "+when(s.NextCheck, now))
	}

	row("Check every", fmt.Sprintf("~%d min", cfg.IntervalMinutes))
	row("Notifications", channels)
	if cfg.NtfyTopic != "" {
		row("ntfy topic", cfg.NtfyTopic)
	}
	row("Grades seen", fmt.Sprint(len(st.Snapshot)))
	if len(s.LastNew) > 0 {
		row("Last new", strings.Join(s.LastNew, ", ")+" ("+clock(s.LastNewAt, now)+")")
	}
	tw.Flush()
	fmt.Fprintln(out)
}

// when gives a clock time with a relative hint: "14:32 (3 min ago)".
func when(t, now time.Time) string {
	return clock(t, now) + " (" + relative(t, now) + ")"
}

// clock gives "14:32", "yesterday 14:32" or "Jan 2 14:32".
func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case t.Add(24*time.Hour).Format("2006-01-02") == now.Format("2006-01-02"):
		return "yesterday " + t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// relative gives "3 min ago", "in 12 min", "2 h ago" or "3 days ago".
func relative(t, now time.Time) string {
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	var s string
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		s = fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		s = fmt.Sprintf("%d h", int(d.Hours()))
	default:
		s = fmt.Sprintf("%d days", int(d.Hours()/24))
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}
