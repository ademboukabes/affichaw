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
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

var defaultHosts = []string{"https://progres.mesrs.dz", "https://api-webetu.mesrs.dz"}

const maxAttempts = 3

var (
	// ErrBadCredentials means the server refused the studentID/password.
	ErrBadCredentials = errors.New("wrong student ID or password")
	// ErrNetwork means no PROGRES host could be reached (no answer at all).
	ErrNetwork = errors.New("cannot reach the PROGRES server")
	// ErrUnauthorized means the token is no longer accepted.
	ErrUnauthorized = errors.New("session expired")
	// ErrMFA means the account has two-factor authentication enabled, which
	// affichaw cannot complete yet.
	ErrMFA = errors.New("two-factor authentication (2FA) is enabled on this account, " +
		"which affichaw does not support yet. Turn it off in the PROGRES app (Settings > 2FA) and try again")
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
		hosts: hostsFromEnv(),
	}
}

// hostsFromEnv returns the PROGRES hosts, or the comma-separated list in
// AFFICHAW_API_URL when set. That variable is for testing against a fake
// server such as demo/server.
func hostsFromEnv() []string {
	var hosts []string
	for _, h := range strings.Split(os.Getenv("AFFICHAW_API_URL"), ",") {
		if h = strings.TrimRight(strings.TrimSpace(h), "/"); h != "" {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return defaultHosts
	}
	return hosts
}

// NewWithHosts returns a client that talks to other hosts, such as a local
// fake server in tests.
func NewWithHosts(hosts ...string) *Client {
	c := New()
	c.hosts = hosts
	return c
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
func (c *Client) Login(studentID, password string) error {
	body, _ := json.Marshal(map[string]string{"username": studentID, "password": password})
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
		return fmt.Errorf("the PROGRES server answered %d", resp.StatusCode)
	}

	var r struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(data, &r)
	if r.Token == "" {
		if mentionsMFA(data) {
			return ErrMFA
		}
		return errors.New("unexpected login response (no token)")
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
		return "", time.Time{}, errors.New("invalid token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("invalid token: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", time.Time{}, fmt.Errorf("invalid token: %w", err)
	}
	var uuid string
	for _, k := range []string{"uuid", "sub", "identifiant", "userId", "uid"} {
		if v, ok := claims[k].(string); ok && v != "" {
			uuid = v
			break
		}
	}
	if uuid == "" {
		return "", time.Time{}, errors.New("token has no uuid")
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
		return fmt.Errorf("GET %s: error %d", path, resp.StatusCode)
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

// Enrollment is one enrollment (one academic year in one program).
type Enrollment struct {
	ID           int    `json:"id"`
	AcademicYear string `json:"anneeAcademiqueCode"`
	Level        string `json:"codeNiveau"`
	LevelName    string `json:"niveauLibelleLongLt"`
	Specialty    string `json:"ofLlSpecialite"`
	University   string `json:"llEtablissementLatin"`
	LastName     string `json:"individuNomLatin"`
	FirstName    string `json:"individuPrenomLatin"`
}

// ExamGrade is an exam grade. Note is nil until the grade is entered.
type ExamGrade struct {
	Period
	Subject        string   `json:"mcLibelleFr"`
	Note           *float64 `json:"noteExamen"`
	Coefficient    float64  `json:"rattachementMcCoefficient"`
	Session        string   `json:"planningSessionIntitule"`
	AppealDeadline string   `json:"dateLimiteDepotRecours"`
}

// IsMakeup reports whether the grade belongs to the make-up session.
func (n ExamGrade) IsMakeup() bool {
	return strings.Contains(strings.ToLower(n.Session), "ratt")
}

// Period tells which semester a grade belongs to. The official app reads
// these field names, but which ones come with each grade is not documented:
// all are optional.
type Period struct {
	PeriodLabel     string `json:"periodeLibelleFr"`
	PeriodLongLabel string `json:"periodeLibelleLongLt"`
	IDPeriode       *int64 `json:"idPeriode"`
	PeriodeID       *int64 `json:"periodeId"`
}

// PeriodName returns a readable semester name ("Semestre 6"), or "".
func (p Period) PeriodName() string {
	if p.PeriodLabel != "" {
		return p.PeriodLabel
	}
	return p.PeriodLongLabel
}

// PeriodID returns the semester id as text, or "".
func (p Period) PeriodID() string {
	for _, id := range []*int64{p.IDPeriode, p.PeriodeID} {
		if id != nil {
			return strconv.FormatInt(*id, 10)
		}
	}
	return ""
}

// CCGrade is a continuous-assessment grade.
type CCGrade struct {
	Period
	Subject string   `json:"mcLibelleFr"`
	Note    *float64 `json:"noteCC"`
}

// SemesterReport is a semester transcript.
type SemesterReport struct {
	Semester string   `json:"periodeLibelleFr"`
	Average  *float64 `json:"moyenne"`
}

// AnnualReport is the yearly summary.
type AnnualReport struct {
	Average  *float64 `json:"moyenne"`
	Decision string   `json:"typeDecisionLibelleFr"`
}

// Enrollments lists the enrollments.
func (c *Client) Enrollments() ([]Enrollment, error) {
	var v []Enrollment
	err := c.get("/api/infos/bac/"+c.uuid+"/dias", &v)
	return v, err
}

// CurrentEnrollment returns the most recent enrollment.
func (c *Client) CurrentEnrollment() (Enrollment, error) {
	dias, err := c.Enrollments()
	if err != nil {
		return Enrollment{}, err
	}
	if len(dias) == 0 {
		return Enrollment{}, errors.New("no enrollment found on this account")
	}
	sort.SliceStable(dias, func(i, j int) bool {
		return dias[i].AcademicYear > dias[j].AcademicYear
	})
	return dias[0], nil
}

// ExamGrades returns the exam grades of an enrollment.
func (c *Client) ExamGrades(dia int) ([]ExamGrade, error) {
	var v []ExamGrade
	err := c.get(fmt.Sprintf("/api/infos/planningSession/dia/%d/noteExamens", dia), &v)
	return v, err
}

// CCGrades returns the continuous-assessment grades of an enrollment.
func (c *Client) CCGrades(dia int) ([]CCGrade, error) {
	var v []CCGrade
	err := c.get(fmt.Sprintf("/api/infos/controleContinue/dia/%d/notesCC", dia), &v)
	return v, err
}

// SemesterReports returns the semester transcripts of an enrollment.
func (c *Client) SemesterReports(dia int) ([]SemesterReport, error) {
	var v []SemesterReport
	err := c.get(fmt.Sprintf("/api/infos/bac/%s/dias/%d/periode/bilans", c.uuid, dia), &v)
	return v, err
}

// AnnualReport returns the latest yearly summary, or nil when none is published.
func (c *Client) AnnualReport(dia int) (*AnnualReport, error) {
	var v []AnnualReport
	if err := c.get(fmt.Sprintf("/api/infos/bac/%s/dia/%d/annuel/bilan", c.uuid, dia), &v); err != nil {
		return nil, err
	}
	if len(v) == 0 {
		return nil, nil
	}
	return &v[len(v)-1], nil
}
