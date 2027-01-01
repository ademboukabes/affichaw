// Package store keeps affichaw's files in ~/.config/affichaw (mode 0600) and
// the password in the OS keychain.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"
)

const keyringService = "affichaw"

// Config is what the user chose during setup.
type Config struct {
	StudentID string `json:"student_id"`
	// LegacyMatricule is read from configs written before v0.2, then moved
	// to StudentID.
	LegacyMatricule string `json:"matricule,omitempty"`
	IntervalMinutes int    `json:"interval_minutes"`
	ShowGrades      bool   `json:"show_grades"`

	Desktop bool `json:"desktop"`

	NtfyServer string `json:"ntfy_server,omitempty"`
	NtfyTopic  string `json:"ntfy_topic,omitempty"`

	TelegramToken  string `json:"telegram_token,omitempty"`
	TelegramChatID int64  `json:"telegram_chat_id,omitempty"`
}

// StateVersion changes when the snapshot keys change. A state saved with
// another version is ignored, so the next check records a new baseline
// instead of reporting every grade as new.
const StateVersion = 2

// State is the last snapshot of published grades, per enrollment.
type State struct {
	Version      int               `json:"version"`
	EnrollmentID int               `json:"enrollment_id"`
	Snapshot     map[string]string `json:"snapshot"`
	// Baselined lists the pages (exams, cc, semester, annual) read at least
	// once. Items of a page read for the first time are not alerted.
	Baselined map[string]bool `json:"baselined,omitempty"`
	Status    Status          `json:"status"`
}

// Status describes the watcher's recent activity, for 'affichaw status'.
type Status struct {
	LastCheck time.Time `json:"last_check,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	Warning   string    `json:"warning,omitempty"`   // pages that failed in the last check
	NextCheck time.Time `json:"next_check,omitzero"` // zero: not scheduled
	LastNew   []string  `json:"last_new,omitempty"`  // grades of the last alert
	LastNewAt time.Time `json:"last_new_at,omitzero"`
}

// Dir returns the config directory, creating it when needed.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(home, ".config", "affichaw")
	return d, os.MkdirAll(d, 0o700)
}

func file(name string) (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

func writeJSON(name string, v any) error {
	p, err := file(name)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), name+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func readJSON(name string, v any) error {
	p, err := file(name)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// LoadConfig reads the config. ok is false when there is none yet.
func LoadConfig() (c Config, ok bool, err error) {
	err = readJSON("config.json", &c)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false, nil
	}
	if c.StudentID == "" {
		c.StudentID = c.LegacyMatricule
	}
	c.LegacyMatricule = ""
	return c, err == nil, err
}

// SaveConfig writes the config.
func SaveConfig(c Config) error { return writeJSON("config.json", c) }

// LoadState reads the last snapshot; a missing file gives an empty state.
func LoadState() (State, error) {
	var s State
	err := readJSON("state.json", &s)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return s, err
}

// SaveState writes the snapshot.
func SaveState(s State) error { return writeJSON("state.json", s) }

// UpdateStatus changes only the status part of the saved state.
func UpdateStatus(f func(*Status)) error {
	s, err := LoadState()
	if err != nil {
		return err
	}
	f(&s.Status)
	return SaveState(s)
}

// Reset deletes every file and the stored password.
func Reset(studentID string) error {
	d, err := Dir()
	if err != nil {
		return err
	}
	if studentID != "" {
		_ = DeletePassword(studentID)
	}
	return os.RemoveAll(d)
}

// SavePassword stores the password in the OS keychain.
func SavePassword(studentID, password string) error {
	return keyring.Set(keyringService, studentID, password)
}

// LoadPassword reads the password: the AFFICHAW_PASSWORD environment variable
// wins (for servers without a keychain), then the OS keychain.
func LoadPassword(studentID string) (string, error) {
	if p := os.Getenv("AFFICHAW_PASSWORD"); p != "" {
		return p, nil
	}
	return keyring.Get(keyringService, studentID)
}

// DeletePassword removes the password from the keychain.
func DeletePassword(studentID string) error {
	return keyring.Delete(keyringService, studentID)
}
