// Package watcher polls PROGRES and reports grades that were just published.
package watcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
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
	kindRatt   = "ratt"
	kindCC     = "cc"
	kindSem    = "sem"
	kindAnnuel = "annuel"
)

// Snapshot maps an item key ("exam|Théorie des graphes") to its value.
type Snapshot map[string]string

// Change is one item that appeared or whose value changed.
type Change struct {
	Kind, Label, Old, New string
}

// Fetch reads every grade of an enrollment that is already published.
func Fetch(c *progres.Client, dia int) (Snapshot, error) {
	s := Snapshot{}

	exams, err := c.NotesExamen(dia)
	if err != nil {
		return nil, err
	}
	for _, n := range exams {
		if n.Note == nil {
			continue
		}
		kind := kindExam
		if n.IsRattrapage() {
			kind = kindRatt
		}
		s[kind+"|"+n.Matiere] = fmtNote(*n.Note)
	}

	ccs, err := c.NotesCC(dia)
	if err != nil {
		return nil, err
	}
	for _, n := range ccs {
		if n.Note != nil {
			s[kindCC+"|"+n.Matiere] = fmtNote(*n.Note)
		}
	}

	bilans, err := c.Bilans(dia)
	if err != nil {
		return nil, err
	}
	for _, b := range bilans {
		if b.Moyenne != nil && *b.Moyenne > 0 {
			s[kindSem+"|"+b.Periode] = fmtNote(*b.Moyenne)
		}
	}

	an, err := c.Annuel(dia)
	if err != nil {
		return nil, err
	}
	if an != nil && (an.Decision != "" || (an.Moyenne != nil && *an.Moyenne > 0)) {
		v := an.Decision
		if an.Moyenne != nil && *an.Moyenne > 0 {
			v = strings.TrimSpace(fmtNote(*an.Moyenne) + " " + v)
		}
		s[kindAnnuel+"|Bilan annuel"] = v
	}
	return s, nil
}

func fmtNote(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Diff lists the items of cur that are new or changed compared with prev.
func Diff(prev, cur Snapshot) []Change {
	var out []Change
	for k, v := range cur {
		if old, ok := prev[k]; ok && old == v {
			continue
		}
		kind, label, _ := strings.Cut(k, "|")
		out = append(out, Change{Kind: kind, Label: label, Old: prev[k], New: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind+out[i].Label < out[j].Kind+out[j].Label })
	return out
}

func kindName(k string) string {
	switch k {
	case kindExam:
		return "Examen"
	case kindRatt:
		return "Rattrapage"
	case kindCC:
		return "TD/TP (CC)"
	case kindSem:
		return "Moyenne"
	case kindAnnuel:
		return "Résultat"
	}
	return k
}

// Message turns changes into one notification.
func Message(changes []Change, showGrades bool) notify.Message {
	title := "📢 Affichaw ! Nouvelle note sur PROGRES"
	if len(changes) > 1 {
		title = fmt.Sprintf("📢 Affichaw ! %d nouvelles notes sur PROGRES", len(changes))
	}
	var lines []string
	for _, c := range changes {
		line := fmt.Sprintf("%s · %s", c.Label, kindName(c.Kind))
		if showGrades {
			val := c.New
			if c.Kind != kindAnnuel {
				val += "/20"
			}
			line += " : " + val
			if c.Old != "" {
				line += " (avant " + c.Old + ")"
			}
		} else if c.Old != "" {
			line += " (modifiée)"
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
}

// ensureLogin logs in when there is no valid token.
func (w *Watcher) ensureLogin() error {
	if w.Client.TokenValid() {
		return nil
	}
	return w.Client.Login(w.Cfg.Matricule, w.Password)
}

// Check polls once. It returns the changes found, after saving them.
func (w *Watcher) Check() ([]Change, error) {
	if err := w.ensureLogin(); err != nil {
		return nil, err
	}
	dia, err := w.Client.CurrentDia()
	if errors.Is(err, progres.ErrUnauthorized) {
		if err = w.Client.Login(w.Cfg.Matricule, w.Password); err == nil {
			dia, err = w.Client.CurrentDia()
		}
	}
	if err != nil {
		return nil, err
	}
	cur, err := Fetch(w.Client, dia.ID)
	if err != nil {
		return nil, err
	}

	st, err := store.LoadState()
	if err != nil {
		return nil, err
	}
	first := st.DiaID != dia.ID || st.Snapshot == nil
	var changes []Change
	if first {
		w.Log.Printf("Référence enregistrée pour %s %s (%s) : %d note(s) déjà affichée(s). "+
			"Tu seras notifié(e) pour les prochaines.", dia.CodeNiveau, dia.OfLlSpecialite, dia.AnneeAcademiqueCode, len(cur))
	} else {
		changes = Diff(Snapshot(st.Snapshot), cur)
		// Keep items that vanished (the server sometimes hides grades for a
		// while): if they come back unchanged, no second alert.
		for k, v := range st.Snapshot {
			if _, ok := cur[k]; !ok {
				cur[k] = v
			}
		}
	}

	if len(changes) > 0 {
		msg := Message(changes, w.Cfg.ShowGrades)
		if err := w.Notifier.Send(msg); err != nil {
			w.Log.Printf("⚠️  notification partiellement échouée : %v", err)
		}
		w.Log.Printf("🔔 %s\n%s", msg.Title, indent(Message(changes, true).Body))
	}
	if err := store.SaveState(store.State{DiaID: dia.ID, Snapshot: cur}); err != nil {
		return changes, err
	}
	return changes, nil
}

func indent(s string) string { return "   " + strings.ReplaceAll(s, "\n", "\n   ") }

// Run polls until ctx is done.
func (w *Watcher) Run(ctx context.Context) error {
	interval := time.Duration(w.Cfg.IntervalMinutes) * time.Minute
	failures := 0
	for {
		changes, err := w.Check()
		wait := interval
		switch {
		case errors.Is(err, progres.ErrBadCredentials), errors.Is(err, progres.ErrMFA):
			_ = w.Notifier.Send(notify.Message{Title: "⚠️ Affichaw arrêté", Body: err.Error()})
			return err
		case err != nil:
			failures++
			// Back off when PROGRES is down, without hammering it.
			wait = min(interval*time.Duration(1<<min(failures, 3))/2, 60*time.Minute)
			w.Log.Printf("⚠️  %v (nouvel essai dans %s)", err, wait.Round(time.Second))
		default:
			failures = 0
			if len(changes) == 0 {
				w.Log.Printf("Rien de nouveau.")
			}
		}
		// ±20 % jitter so that many students do not hit the server together.
		wait = time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64()))
		w.Log.Printf("Prochaine vérification vers %s.", time.Now().Add(wait).Format("15:04"))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}
