// Command server is a fake PROGRES API for testing affichaw without waiting
// for a teacher to publish a grade. Any student ID and password are accepted.
//
//	go run ./demo/server                          # listens on 127.0.0.1:8765
//	curl -X POST http://127.0.0.1:8765/publish    # publish the next grade
//	curl -X POST http://127.0.0.1:8765/reset      # back to no grades
//	curl http://127.0.0.1:8765/                   # show the current grades
//
// Point affichaw at it with AFFICHAW_API_URL=http://127.0.0.1:8765.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sync"
)

const uuid = "00000000-0000-4000-8000-000000000001"

type grade struct {
	Subject string
	Session string
	Period  int64
	Kind    string // "exam" or "cc"
	Note    *float64
}

var (
	mu     sync.Mutex
	grades []grade
)

func reset() {
	grades = []grade{
		{Subject: "Théorie des graphes", Session: "session_1", Period: 5, Kind: "exam"},
		{Subject: "Réseaux", Session: "session_1", Period: 5, Kind: "exam"},
		{Subject: "Anglais", Session: "session_1", Period: 5, Kind: "exam"},
		{Subject: "Anglais", Session: "session_1", Period: 6, Kind: "exam"},
		{Subject: "Réseaux", Period: 5, Kind: "cc"},
		{Subject: "Compilation", Session: "rattrappage", Period: 5, Kind: "exam"},
	}
}

func token() string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." +
		enc([]byte(`{"uuid":"`+uuid+`","exp":4102444800}`)) + ".demo"
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	reset()
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/authentication/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"token": token()})
	})
	mux.HandleFunc("GET /api/infos/bac/"+uuid+"/dias", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []map[string]any{{
			"id": 1, "anneeAcademiqueCode": "2026/2027", "codeNiveau": "L3",
			"ofLlSpecialite": "Informatique", "individuNomLatin": "DEMO", "individuPrenomLatin": "Student",
		}})
	})
	mux.HandleFunc("GET /api/infos/planningSession/dia/1/noteExamens", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := []map[string]any{}
		for _, g := range grades {
			if g.Kind == "exam" {
				out = append(out, map[string]any{
					"mcLibelleFr": g.Subject, "noteExamen": g.Note, "rattachementMcCoefficient": 2,
					"planningSessionIntitule": g.Session, "idPeriode": g.Period,
				})
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/infos/controleContinue/dia/1/notesCC", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := []map[string]any{}
		for _, g := range grades {
			if g.Kind == "cc" {
				out = append(out, map[string]any{"mcLibelleFr": g.Subject, "noteCC": g.Note, "idPeriode": g.Period})
			}
		}
		writeJSON(w, out)
	})
	for _, p := range []string{
		"GET /api/infos/bac/" + uuid + "/dias/1/periode/bilans",
		"GET /api/infos/bac/" + uuid + "/dia/1/annuel/bilan",
	} {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, []any{}) })
	}

	mux.HandleFunc("POST /publish", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for i := range grades {
			if grades[i].Note == nil {
				n := float64(rand.IntN(33)+8) / 2 // 4 to 20, by halves
				grades[i].Note = &n
				fmt.Fprintf(w, "published: %s (%s, S%d) = %g/20\n", grades[i].Subject, grades[i].Kind, grades[i].Period, n)
				return
			}
		}
		fmt.Fprintln(w, "every grade is already published: POST /reset to start again")
	})
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reset()
		fmt.Fprintln(w, "reset: no grade published")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for _, g := range grades {
			v := "not published"
			if g.Note != nil {
				v = fmt.Sprintf("%g/20", *g.Note)
			}
			fmt.Fprintf(w, "%-20s %-5s S%d  %s\n", g.Subject, g.Kind, g.Period, v)
		}
	})

	addr := "127.0.0.1:8765"
	log.Printf("fake PROGRES on http://%s (POST /publish to publish a grade)", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
