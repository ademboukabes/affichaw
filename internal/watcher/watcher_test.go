package watcher

import (
	"strings"
	"testing"
)

func TestDiff(t *testing.T) {
	prev := Snapshot{"exam|Algo": "12", "cc|Algo": "14"}
	cur := Snapshot{"exam|Algo": "13", "cc|Algo": "14", "exam|Réseaux": "9.5"}
	got := Diff(prev, cur)
	if len(got) != 2 {
		t.Fatalf("want 2 changes, got %+v", got)
	}
	if got[0] != (Change{Kind: "exam", Label: "Algo", Old: "12", New: "13"}) {
		t.Errorf("changed grade: %+v", got[0])
	}
	if got[1] != (Change{Kind: "exam", Label: "Réseaux", New: "9.5"}) {
		t.Errorf("new grade: %+v", got[1])
	}
	if d := Diff(cur, cur); len(d) != 0 {
		t.Errorf("no change expected, got %+v", d)
	}
}

func TestMessage(t *testing.T) {
	ch := []Change{{Kind: "exam", Label: "Algo", New: "16"}}
	m := Message(ch, true)
	if !strings.Contains(m.Body, "Algo · Examen : 16/20") {
		t.Errorf("body with grade: %q", m.Body)
	}
	if m := Message(ch, false); strings.Contains(m.Body, "16") {
		t.Errorf("grade must be hidden: %q", m.Body)
	}
	if m := Message(append(ch, ch...), true); !strings.Contains(m.Title, "2 nouvelles notes") {
		t.Errorf("plural title: %q", m.Title)
	}
}
