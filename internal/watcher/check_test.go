package watcher

import (
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ademboukabes/affichaw/internal/notify"
	"github.com/ademboukabes/affichaw/internal/progres"
	"github.com/ademboukabes/affichaw/internal/store"
)

type fakeNotifier struct{ got []notify.Message }

func (f *fakeNotifier) Name() string                { return "fake" }
func (f *fakeNotifier) Send(m notify.Message) error { f.got = append(f.got, m); return nil }

// fakeProgres serves the PROGRES paths; exams and annual can change between
// checks. annual == "" makes the annual page fail with 500.
type fakeProgres struct {
	exams, annual string
	diaCalls      atomic.Int32
}

func (f *fakeProgres) start(t *testing.T) *progres.Client {
	enc := base64.RawURLEncoding.EncodeToString
	token := enc([]byte(`{}`)) + "." + enc([]byte(fmt.Sprintf(`{"uuid":"u","exp":%d}`, time.Now().Add(time.Hour).Unix()))) + ".s"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/authentication/v1/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"token":%q}`, token)
	})
	mux.HandleFunc("GET /api/infos/bac/u/dias", func(w http.ResponseWriter, r *http.Request) {
		f.diaCalls.Add(1)
		fmt.Fprint(w, `[{"id":9,"anneeAcademiqueCode":"2026/2027"}]`)
	})
	mux.HandleFunc("GET /api/infos/planningSession/dia/9/noteExamens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, f.exams)
	})
	mux.HandleFunc("GET /api/infos/controleContinue/dia/9/notesCC", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/infos/bac/u/dias/9/periode/bilans", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/infos/bac/u/dia/9/annuel/bilan", func(w http.ResponseWriter, r *http.Request) {
		if f.annual == "" {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, f.annual)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return progres.NewWithHosts(srv.URL)
}

func TestCheckEndToEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fp := &fakeProgres{
		// Same subject in two semesters; S6 not graded yet.
		exams: `[{"mcLibelleFr":"Anglais","noteExamen":12,"idPeriode":5},
		         {"mcLibelleFr":"Anglais","noteExamen":null,"idPeriode":6}]`,
		annual: "", // fails
	}
	fn := &fakeNotifier{}
	w := &Watcher{
		Cfg:      store.Config{StudentID: "x"},
		Client:   fp.start(t),
		Notifier: notify.Multi{fn},
		Log:      log.New(io.Discard, "", 0),
	}

	// 1. First check: baseline, no alert, the failing page does not block.
	if ch, err := w.Check(); err != nil || len(ch) != 0 {
		t.Fatalf("first check: %v, %v", ch, err)
	}
	st, _ := store.LoadState()
	if st.Baselined[srcAnnual] || !st.Baselined[srcExams] || st.Status.Warning == "" {
		t.Fatalf("state after first check: %+v", st)
	}

	// 2. S6 English published, annual page works again.
	fp.exams = `[{"mcLibelleFr":"Anglais","noteExamen":12,"idPeriode":5},
	             {"mcLibelleFr":"Anglais","noteExamen":15,"idPeriode":6}]`
	fp.annual = `[{"moyenne":13.2,"typeDecisionLibelleFr":"Admis"}]`
	ch, err := w.Check()
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0] != (Change{Kind: kindExam, Label: "Anglais", New: "15"}) {
		t.Fatalf("want only the new S6 grade (not a change of S5), got %+v", ch)
	}
	if len(fn.got) != 1 {
		t.Fatalf("want 1 notification, got %d", len(fn.got))
	}

	// 3. Nothing new.
	if ch, err := w.Check(); err != nil || len(ch) != 0 {
		t.Fatalf("third check: %v, %v", ch, err)
	}
	if n := fp.diaCalls.Load(); n != 1 {
		t.Errorf("enrollment list fetched %d times, want 1 (cached)", n)
	}
}

func TestKeysWithoutPeriod(t *testing.T) {
	k := keyMaker{}
	a := k.key(kindExam, "Anglais", progres.Period{})
	b := k.key(kindExam, "Anglais", progres.Period{})
	if a == b {
		t.Fatalf("duplicate keys: %q", a)
	}
	c := k.key(kindExam, "Anglais", progres.Period{PeriodLabel: "Semestre 6"})
	if c != "exam|Anglais (Semestre 6)" {
		t.Errorf("key with semester name = %q", c)
	}
	d := Diff(Snapshot{}, Snapshot{b: "10"})
	if d[0].Label != "Anglais" {
		t.Errorf("hidden part shown in label: %q", d[0].Label)
	}
}
