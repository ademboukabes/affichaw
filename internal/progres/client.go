// Package progres talks to the PROGRES (WebEtu) API of MESRS.
//
// The API is unofficial and undocumented; paths and behaviours come from
// progress-cli (docs/API.md) and the official Android app.
package progres

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

var defaultHosts = []string{"https://progres.mesrs.dz", "https://api-webetu.mesrs.dz"}

const maxAttempts = 3

var (
	// ErrBadCredentials means the server refused the matricule/password.
	ErrBadCredentials = errors.New("matricule ou mot de passe incorrect")
	// ErrNetwork means no PROGRES host could be reached (no answer at all).
	ErrNetwork = errors.New("serveur PROGRES injoignable")
	// ErrUnauthorized means the token is no longer accepted.
	ErrUnauthorized = errors.New("session expirée")
	// ErrMFA means the account has two-factor authentication enabled, which
	// affichaw cannot complete yet.
	ErrMFA = errors.New("la double authentification (2FA) est activée sur ce compte : " +
		"affichaw ne la gère pas encore. Désactive-la dans l'app PROGRES (Paramètres → 2FA) puis relance")
)

// Client is a small PROGRES API client. It is safe for use by one goroutine.
type Client struct {
	http      *http.Client
	hosts     []string
	preferred int

	token string
	uuid  string
	exp   time.Time
}

// New returns a client with the TLS settings the PROGRES servers need.
func New() *Client {
	// The server randomly rejects handshakes that offer Go's default
	// post-quantum key exchange (ML-KEM): only offer the classic curves.
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{
		CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384},
	}
	return &Client{
		http:  &http.Client{Timeout: 25 * time.Second, Transport: tr},
		hosts: defaultHosts,
	}
}

// UUID returns the student's uuid, read from the token.
func (c *Client) UUID() string { return c.uuid }

// ClearToken forgets the token, so that the next call logs in again.
func (c *Client) ClearToken() { c.token = "" }

// TokenValid reports whether a token is held and is not about to expire.
func (c *Client) TokenValid() bool {
	return c.token != "" && (c.exp.IsZero() || time.Until(c.exp) > 5*time.Minute)
}

// Login authenticates and keeps the token for the next calls.
func (c *Client) Login(matricule, password string) error {
	body, _ := json.Marshal(map[string]string{"username": matricule, "password": password})
	resp, err := c.do(func(host string) (*http.Request, error) {
		req, err := http.NewRequest("POST", host+"/api/authentication/v1/", bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
		}
		return req, err
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		if mentionsMFA(data) {
			return ErrMFA
		}
		return ErrBadCredentials
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("le serveur PROGRES a répondu %d", resp.StatusCode)
	}

	var r struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(data, &r)
	if r.Token == "" {
		if mentionsMFA(data) {
			return ErrMFA
		}
		return errors.New("réponse de connexion inattendue (pas de token)")
	}
	uuid, exp, err := parseToken(r.Token)
	if err != nil {
		return err
	}
	c.token, c.uuid, c.exp = r.Token, uuid, exp
	return nil
}

func mentionsMFA(body []byte) bool {
	s := strings.ToLower(string(body))
	return strings.Contains(s, "mfa") || strings.Contains(s, "2fa") || strings.Contains(s, "otp")
}

// parseToken reads the uuid and exp claims of the JWT. The signature is not
// checked: the server does that.
func parseToken(tok string) (string, time.Time, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return "", time.Time{}, errors.New("token invalide")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("token invalide: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", time.Time{}, fmt.Errorf("token invalide: %w", err)
	}
	var uuid string
	for _, k := range []string{"uuid", "sub", "identifiant", "userId", "uid"} {
		if v, ok := claims[k].(string); ok && v != "" {
			uuid = v
			break
		}
	}
	if uuid == "" {
		return "", time.Time{}, errors.New("token sans uuid")
	}
	var exp time.Time
	if f, ok := claims["exp"].(float64); ok && f > 0 {
		exp = time.Unix(int64(f), 0)
	}
	return uuid, exp, nil
}

// do sends a request, switching host when the connection fails.
func (c *Client) do(build func(host string) (*http.Request, error)) (*http.Response, error) {
	var lastErr error
	for i := range maxAttempts {
		if i > 0 {
			time.Sleep(time.Duration(i) * 500 * time.Millisecond)
		}
		h := (c.preferred + i) % len(c.hosts)
		req, err := build(c.hosts[h])
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "affichaw")
		resp, err := c.http.Do(req)
		if err == nil {
			c.preferred = h
			return resp, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("%w: %v", ErrNetwork, lastErr)
}

func (c *Client) get(path string, v any) error {
	resp, err := c.do(func(host string) (*http.Request, error) {
		req, err := http.NewRequest("GET", host+path, nil)
		if err == nil {
			req.Header.Set("authorization", c.token) // raw token, no "Bearer "
			req.Header.Set("Accept", "application/json")
		}
		return req, err
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s: erreur %d", path, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

// ---------------------------------------------------------------------------
// Data
// ---------------------------------------------------------------------------

// Dia is one enrollment (one academic year in one program).
type Dia struct {
	ID                  int    `json:"id"`
	AnneeAcademiqueCode string `json:"anneeAcademiqueCode"`
	CodeNiveau          string `json:"codeNiveau"`
	NiveauLibelleLongLt string `json:"niveauLibelleLongLt"`
	OfLlSpecialite      string `json:"ofLlSpecialite"`
	Etablissement       string `json:"llEtablissementLatin"`
	Nom                 string `json:"individuNomLatin"`
	Prenom              string `json:"individuPrenomLatin"`
}

// NoteExamen is an exam grade. Note is nil until the grade is entered.
type NoteExamen struct {
	Matiere     string   `json:"mcLibelleFr"`
	Note        *float64 `json:"noteExamen"`
	Coefficient float64  `json:"rattachementMcCoefficient"`
	Session     string   `json:"planningSessionIntitule"`
	DateRecours string   `json:"dateLimiteDepotRecours"`
}

// IsRattrapage reports whether the grade belongs to the make-up session.
func (n NoteExamen) IsRattrapage() bool {
	return strings.Contains(strings.ToLower(n.Session), "ratt")
}

// NoteCC is a continuous-assessment grade.
type NoteCC struct {
	Matiere string   `json:"mcLibelleFr"`
	Note    *float64 `json:"noteCC"`
}

// PeriodeBilan is a semester transcript.
type PeriodeBilan struct {
	Periode string   `json:"periodeLibelleFr"`
	Moyenne *float64 `json:"moyenne"`
}

// BilanAnnuel is the yearly summary.
type BilanAnnuel struct {
	Moyenne  *float64 `json:"moyenne"`
	Decision string   `json:"typeDecisionLibelleFr"`
}

// Dias lists the enrollments.
func (c *Client) Dias() ([]Dia, error) {
	var v []Dia
	err := c.get("/api/infos/bac/"+c.uuid+"/dias", &v)
	return v, err
}

// CurrentDia returns the most recent enrollment.
func (c *Client) CurrentDia() (Dia, error) {
	dias, err := c.Dias()
	if err != nil {
		return Dia{}, err
	}
	if len(dias) == 0 {
		return Dia{}, errors.New("aucune inscription trouvée sur ce compte")
	}
	sort.SliceStable(dias, func(i, j int) bool {
		return dias[i].AnneeAcademiqueCode > dias[j].AnneeAcademiqueCode
	})
	return dias[0], nil
}

// NotesExamen returns the exam grades of an enrollment.
func (c *Client) NotesExamen(dia int) ([]NoteExamen, error) {
	var v []NoteExamen
	err := c.get(fmt.Sprintf("/api/infos/planningSession/dia/%d/noteExamens", dia), &v)
	return v, err
}

// NotesCC returns the continuous-assessment grades of an enrollment.
func (c *Client) NotesCC(dia int) ([]NoteCC, error) {
	var v []NoteCC
	err := c.get(fmt.Sprintf("/api/infos/controleContinue/dia/%d/notesCC", dia), &v)
	return v, err
}

// Bilans returns the semester transcripts of an enrollment.
func (c *Client) Bilans(dia int) ([]PeriodeBilan, error) {
	var v []PeriodeBilan
	err := c.get(fmt.Sprintf("/api/infos/bac/%s/dias/%d/periode/bilans", c.uuid, dia), &v)
	return v, err
}

// Annuel returns the latest yearly summary, or nil when none is published.
func (c *Client) Annuel(dia int) (*BilanAnnuel, error) {
	var v []BilanAnnuel
	if err := c.get(fmt.Sprintf("/api/infos/bac/%s/dia/%d/annuel/bilan", c.uuid, dia), &v); err != nil {
		return nil, err
	}
	if len(v) == 0 {
		return nil, nil
	}
	return &v[len(v)-1], nil
}
