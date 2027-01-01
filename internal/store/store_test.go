package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigMigratesMatricule(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	old := `{"matricule":"202300000000","interval_minutes":15}`
	if err := os.WriteFile(filepath.Join(d, "config.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, ok, err := LoadConfig()
	if err != nil || !ok || c.StudentID != "202300000000" {
		t.Fatalf("got %+v ok=%v err=%v", c, ok, err)
	}
}

func TestStateRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	in := State{Version: StateVersion, EnrollmentID: 7, Snapshot: map[string]string{"exam|Algo": "12"}}
	if err := SaveState(in); err != nil {
		t.Fatal(err)
	}
	out, err := LoadState()
	if err != nil || out.EnrollmentID != 7 || out.Snapshot["exam|Algo"] != "12" {
		t.Fatalf("got %+v, %v", out, err)
	}
}
