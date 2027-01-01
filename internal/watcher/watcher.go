// Package watcher polls PROGRES and reports grades that were just published.
package watcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ademboukabes/affichaw/internal/notify"
	"github.com/ademboukabes/affichaw/internal/progres"
	"github.com/ademboukabes/affichaw/internal/store"
)

// Kinds of published items, used as key prefixes in the snapshot.
const (
	kindExam   = "exam"
	kindMakeup = "makeup"
	kindCC     = "cc"
	kindSem    = "semester"
	kindAnnual = "annual"
)

// Snapshot maps an item key to its value. A key is "kind|label" or
// "kind|label|id": the optional id tells apart two subjects with the same
// name (in two semesters) and is never shown.
type Snapshot map[string]string

// Change is one item that appeared or whose value changed.
type Change struct {
	Kind, Label, Old, New string
}

// Sources are the PROGRES pages affichaw reads. Each is watched on its own,
// so one failing page does not hide grades from the others.
const (
	srcExams    = "exams"
	srcCC       = "cc"
	srcSemester = "semester"
	srcAnnual   = "annual"
)

var sourceNames = map[string]string{
	srcExams:    "exam grades",
	srcCC:       "continuous assessment",
	srcSemester: "semester reports",
	srcAnnual:   "annual report",
}

// sourceOf returns the page a kind of item comes from.
func sourceOf(kind string) string {
	switch kind {
	case kindExam, kindMakeup:
		return srcExams
	case kindCC:
		return srcCC
	case kindSem:
		return srcSemester
	}
	return srcAnnual
}

// Result is what one poll could read.
type Result struct {
	Snapshot Snapshot
	Failed   map[string]error // source -> error, for pages that failed
}

// keyMaker builds unique snapshot keys.
type keyMaker map[string]int

// key returns the key of a subject. The semester name, when PROGRES gives
// one, is part of the label; a semester id only goes in the hidden part.
// Without either, a second subject with the same name gets " #2".
func (k keyMaker) key(kind, subject string, p progres.Period) string {
	label := subject
	if name := p.PeriodName(); name != "" {
		label += " (" + name + ")"
	}
	base := kind + "|" + label
	if id := p.PeriodID(); id != "" {
		base += "|" + id
	}
	k[base]++
	if n := k[base]; n > 1 {
		return fmt.Sprintf("%s|#%d", base, n)
	}
	return base
}

// Fetch reads every grade of an enrollment that is already published. It
// fails only when no page could be read, or when the session or the network
// is the problem; other failures are listed in Result.Failed.
func Fetch(c *progres.Client, dia int) (Result, error) {
	r := Result{Snapshot: Snapshot{}, Failed: map[string]error{}}
	s := r.Snapshot
	keys := keyMaker{}

	fetchers := []struct {
		src string
		fn  func() error
	}{
		{srcExams, func() error {
			exams, err := c.ExamGrades(dia)
			for _, n := range exams {
				kind := kindExam
				if n.IsMakeup() {
					kind = kindMakeup
				}
				k := keys.key(kind, n.Subject, n.Period) // also for null grades, so numbering stays stable
				if n.Note != nil {
					s[k] = fmtGrade(*n.Note)
				}
			}
			return err
		}},
		{srcCC, func() error {
			ccs, err := c.CCGrades(dia)
			for _, n := range ccs {
				k := keys.key(kindCC, n.Subject, n.Period)
				if n.Note != nil {
					s[k] = fmtGrade(*n.Note)
				}
			}
			return err
		}},
		{srcSemester, func() error {
			bilans, err := c.SemesterReports(dia)
			for _, b := range bilans {
				if b.Average != nil && *b.Average > 0 {
					s[kindSem+"|"+b.Semester] = fmtGrade(*b.Average)
				}
			}
			return err
		}},
		{srcAnnual, func() error {
			an, err := c.AnnualReport(dia)
			if an != nil && (an.Decision != "" || (an.Average != nil && *an.Average > 0)) {
				v := an.Decision
				if an.Average != nil && *an.Average > 0 {
					v = strings.TrimSpace(fmtGrade(*an.Average) + " " + v)
				}
				s[kindAnnual+"|Annual report"] = v
			}
			return err
		}},
	}

	for _, f := range fetchers {
		err := f.fn()
		if err == nil {
			continue
		}
		if errors.Is(err, progres.ErrUnauthorized) || errors.Is(err, progres.ErrNetwork) {
			return Result{}, err
		}
		r.Failed[f.src] = err
	}
	if len(r.Failed) == len(fetchers) {
		return Result{}, r.Failed[srcExams]
	}
	return r, nil
}

func fmtGrade(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Diff lists the items of cur that are new or changed compared with prev.
func Diff(prev, cur Snapshot) []Change {
	var out []Change
	for k, v := range cur {
		if old, ok := prev[k]; ok && old == v {
			continue
		}
		kind, rest, _ := strings.Cut(k, "|")
		label, _, _ := strings.Cut(rest, "|")
		out = append(out, Change{Kind: kind, Label: label, Old: prev[k], New: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind+out[i].Label < out[j].Kind+out[j].Label })
	return out
}

// String names the item, e.g. "Graph Theory - Exam".
func (c Change) String() string { return c.Label + " - " + kindName(c.Kind) }

func kindName(k string) string {
	switch k {
	case kindExam:
		return "Exam"
	case kindMakeup:
		return "Make-up exam"
	case kindCC:
		return "Continuous assessment"
	case kindSem:
		return "Average"
	case kindAnnual:
		return "Result"
	}
	return k
}

// Message turns changes into one notification.
func Message(changes []Change, showGrades bool) notify.Message {
	title := "affichaw: new grade on PROGRES"
	if len(changes) > 1 {
		title = fmt.Sprintf("affichaw: %d new grades on PROGRES", len(changes))
	}
	var lines []string
	for _, c := range changes {
		line := c.String()
		if showGrades {
			val := c.New
			if c.Kind != kindAnnual {
				val += "/20"
			}
			line += ": " + val
			if c.Old != "" {
				line += " (was " + c.Old + ")"
			}
		} else if c.Old != "" {
			line += " (changed)"
		}
		lines = append(lines, line)
	}
	return notify.Message{Title: title, Body: strings.Join(lines, "\n"), URL: "https://progres.mesrs.dz/webfve/"}
}

// Watcher runs the polling loop.
type Watcher struct {
	Cfg      store.Config
	Password string
	Client   *progres.Client
	Notifier notify.Multi
	Log      *log.Logger

	// Online reports whether this machine has internet access. Nil means
	// IsOnline. Tests replace it.
	Online func() bool
	// OfflinePoll is how often connectivity is checked while offline.
	// Zero means one minute.
	OfflinePoll time.Duration

	enr   *progres.Enrollment // cached current enrollment
	enrAt time.Time
}

// IsOnline tells "no internet here" apart from "PROGRES is down" by opening
// a TCP connection to two public DNS resolvers. Nothing is sent.
func IsOnline() bool {
	for _, addr := range []string{"1.1.1.1:443", "8.8.8.8:443"} {
		if conn, err := net.DialTimeout("tcp", addr, 3*time.Second); err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

func (w *Watcher) online() bool {
	if w.Online != nil {
		return w.Online()
	}
	return IsOnline()
}

// waitOnline blocks until the machine is back online. It returns false when
// ctx is cancelled first.
func (w *Watcher) waitOnline(ctx context.Context) bool {
	poll := w.OfflinePoll
	if poll == 0 {
		poll = time.Minute
	}
	w.Log.Printf("No internet connection. Will check again as soon as it is back.")
	for !w.online() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(poll):
		}
	}
	w.Log.Printf("Connection is back, checking now.")
	return true
}

// ensureLogin logs in when there is no valid token.
func (w *Watcher) ensureLogin() error {
	if w.Client.TokenValid() {
		return nil
	}
	return w.Client.Login(w.Cfg.StudentID, w.Password)
}

// Check polls once. It returns the changes found, after saving them.
func (w *Watcher) Check() (changes []Change, err error) {
	defer func() {
		if err != nil {
			w.status(func(s *store.Status) { s.LastCheck, s.LastError = time.Now(), err.Error() })
		}
	}()
	if err := w.ensureLogin(); err != nil {
		return nil, err
	}
	dia, err := w.enrollment()
	if err != nil {
		return nil, err
	}
	res, err := Fetch(w.Client, dia.ID)
	if err != nil {
		return nil, err
	}
	cur := res.Snapshot

	st, err := store.LoadState()
	if err != nil {
		return nil, err
	}
	prev := Snapshot(st.Snapshot)
	baselined := st.Baselined
	if st.Version != store.StateVersion || st.EnrollmentID != dia.ID || st.Snapshot == nil || baselined == nil {
		prev, baselined = Snapshot{}, map[string]bool{}
		w.Log.Printf("Watching %s %s (%s).", dia.Level, dia.Specialty, dia.AcademicYear)
	}

	// Only report pages that were already read once: the first successful
	// read of a page records what is there without alerting.
	for _, c := range Diff(prev, cur) {
		if baselined[sourceOf(c.Kind)] {
			changes = append(changes, c)
		}
	}
	var failed []string
	for _, src := range []string{srcExams, srcCC, srcSemester, srcAnnual} {
		if e, ok := res.Failed[src]; ok {
			failed = append(failed, sourceNames[src])
			w.Log.Printf("warning: cannot read %s: %v", sourceNames[src], e)
			continue
		}
		if !baselined[src] {
			baselined[src] = true
			w.Log.Printf("Baseline saved for %s: %d item(s) already published. You will be notified of new ones.",
				sourceNames[src], countSource(cur, src))
		}
	}
	// Keep items that vanished or whose page failed: if they come back
	// unchanged, no second alert.
	for k, v := range prev {
		if _, ok := cur[k]; !ok {
			cur[k] = v
		}
	}

	if len(changes) > 0 {
		msg := Message(changes, w.Cfg.ShowGrades)
		if err := w.Notifier.Send(msg); err != nil {
			w.Log.Printf("warning: some notifications failed: %v", err)
		}
		w.Log.Printf("%s\n%s", msg.Title, indent(Message(changes, true).Body))
	}
	now := time.Now()
	st.Status.LastCheck, st.Status.LastError = now, ""
	st.Status.Warning = ""
	if len(failed) > 0 {
		st.Status.Warning = "could not read " + strings.Join(failed, ", ")
	}
	if len(changes) > 0 {
		st.Status.LastNew, st.Status.LastNewAt = nil, now
		for _, c := range changes {
			st.Status.LastNew = append(st.Status.LastNew, c.String())
		}
	}
	st.Version, st.EnrollmentID, st.Snapshot, st.Baselined = store.StateVersion, dia.ID, cur, baselined
	if err := store.SaveState(st); err != nil {
		return changes, err
	}
	return changes, nil
}

// countSource counts the items of a snapshot that come from src.
func countSource(s Snapshot, src string) int {
	n := 0
	for k := range s {
		kind, _, _ := strings.Cut(k, "|")
		if sourceOf(kind) == src {
			n++
		}
	}
	return n
}

// enrollmentTTL is how long the current enrollment is reused before asking
// PROGRES again (it only changes once a year).
const enrollmentTTL = 12 * time.Hour

// enrollment returns the current enrollment, from cache when recent.
func (w *Watcher) enrollment() (progres.Enrollment, error) {
	if w.enr != nil && time.Since(w.enrAt) < enrollmentTTL {
		return *w.enr, nil
	}
	e, err := w.Client.CurrentEnrollment()
	if errors.Is(err, progres.ErrUnauthorized) {
		if err = w.Client.Login(w.Cfg.StudentID, w.Password); err == nil {
			e, err = w.Client.CurrentEnrollment()
		}
	}
	if err != nil {
		return progres.Enrollment{}, err
	}
	w.enr, w.enrAt = &e, time.Now()
	return e, nil
}

// status records activity for 'affichaw status'. A failure only gets logged:
// it must not stop the watcher.
func (w *Watcher) status(f func(*store.Status)) {
	if err := store.UpdateStatus(f); err != nil {
		w.Log.Printf("warning: cannot save status: %v", err)
	}
}

func indent(s string) string { return "   " + strings.ReplaceAll(s, "\n", "\n   ") }

// Run polls until ctx is done.
func (w *Watcher) Run(ctx context.Context) error {
	interval := time.Duration(w.Cfg.IntervalMinutes) * time.Minute
	failures := 0
	reauthed := false
	for {
		changes, err := w.Check()
		wait := interval
		switch {
		case errors.Is(err, progres.ErrBadCredentials), errors.Is(err, progres.ErrMFA):
			_ = w.Notifier.Send(notify.Message{Title: "affichaw stopped", Body: err.Error()})
			w.status(func(s *store.Status) { s.NextCheck = time.Time{} })
			return err
		case errors.Is(err, progres.ErrUnauthorized) && !reauthed:
			// Token rejected before its expiry: log in again right away, once.
			reauthed = true
			w.Client.ClearToken()
			w.Log.Printf("PROGRES rejected the session, logging in again.")
			continue
		case errors.Is(err, progres.ErrNetwork) && !w.online():
			// Our own connection is down, not PROGRES: retry as soon as it
			// is back instead of backing off.
			w.status(func(s *store.Status) { s.NextCheck = time.Time{} })
			if !w.waitOnline(ctx) {
				return nil
			}
			continue
		case err != nil:
			failures++
			// Back off when PROGRES is down, without hammering it.
			wait = min(interval*time.Duration(1<<min(failures, 3))/2, 60*time.Minute)
			w.Log.Printf("error: %v (retrying in %s)", err, wait.Round(time.Second))
		default:
			failures, reauthed = 0, false
			if len(changes) == 0 {
				w.Log.Printf("Nothing new.")
			}
		}
		// +-20% jitter so that many students do not hit the server together.
		wait = time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64()))
		next := time.Now().Add(wait)
		w.status(func(s *store.Status) { s.NextCheck = next })
		w.Log.Printf("Next check around %s.", next.Format("15:04"))
		woke, ok := sleepWall(ctx, wait, 30*time.Second, time.Now)
		if !ok {
			return nil
		}
		if woke {
			w.Log.Printf("Woke up from sleep, checking now.")
		}
	}
}

// sleepWall waits d of wall-clock time, checking every tick. Go timers count
// monotonic time, which stops while the computer sleeps, so a plain timer
// would fire up to d after waking. It returns woke=true as soon as a jump in
// the wall clock shows that the machine was asleep, and ok=false when ctx is
// cancelled.
func sleepWall(ctx context.Context, d, tick time.Duration, now func() time.Time) (woke, ok bool) {
	last := now().Round(0) // Round(0) drops the monotonic reading
	deadline := last.Add(d)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, false
		case <-t.C:
		}
		n := now().Round(0)
		if n.Sub(last) > tick+time.Minute {
			return true, true
		}
		if !n.Before(deadline) {
			return false, true
		}
		last = n
	}
}
