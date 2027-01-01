package progres

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fakeToken(uuid string, exp time.Time) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." +
		enc([]byte(fmt.Sprintf(`{"uuid":%q,"exp":%d}`, uuid, exp.Unix()))) + ".sig"
}

func server(t *testing.T, login func(w http.ResponseWriter)) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/authentication/v1/", func(w http.ResponseWriter, r *http.Request) { login(w) })
	mux.HandleFunc("GET /api/infos/bac/u-1/dias", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("authorization") == "" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `[{"id":1,"anneeAcademiqueCode":"2024/2025"},{"id":2,"anneeAcademiqueCode":"2025/2026"}]`)
	})
	mux.HandleFunc("GET /api/infos/planningSession/dia/2/noteExamens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"mcLibelleFr":"Algo","noteExamen":null},{"mcLibelleFr":"BDD","noteExamen":15.5,"planningSessionIntitule":"rattrappage"}]`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New()
	c.hosts = []string{srv.URL}
	return c
}

func TestLoginAndFetch(t *testing.T) {
	c := server(t, func(w http.ResponseWriter) {
		fmt.Fprintf(w, `{"token":%q}`, fakeToken("u-1", time.Now().Add(24*time.Hour)))
	})
	if err := c.Login("2023", "pw"); err != nil {
		t.Fatal(err)
	}
	if c.UUID() != "u-1" || !c.TokenValid() {
		t.Fatalf("uuid=%q valid=%v", c.UUID(), c.TokenValid())
	}
	dia, err := c.CurrentEnrollment()
	if err != nil || dia.ID != 2 {
		t.Fatalf("current dia = %+v, %v", dia, err)
	}
	notes, err := c.ExamGrades(dia.ID)
	if err != nil || len(notes) != 2 || notes[0].Note != nil || *notes[1].Note != 15.5 || !notes[1].IsMakeup() {
		t.Fatalf("notes = %+v, %v", notes, err)
	}
}

func TestLoginErrors(t *testing.T) {
	c := server(t, func(w http.ResponseWriter) { w.WriteHeader(401) })
	if err := c.Login("x", "y"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("want bad credentials, got %v", err)
	}
	c = server(t, func(w http.ResponseWriter) { fmt.Fprint(w, `{"mfaRequired":true}`) })
	if err := c.Login("x", "y"); !errors.Is(err, ErrMFA) {
		t.Errorf("want MFA, got %v", err)
	}
}

func TestUnreachableIsErrNetwork(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there any more
	c := New()
	c.hosts = []string{url}
	if err := c.Login("x", "y"); !errors.Is(err, ErrNetwork) {
		t.Errorf("want ErrNetwork, got %v", err)
	}
}
