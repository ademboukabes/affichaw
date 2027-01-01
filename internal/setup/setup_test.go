package setup

import (
	"regexp"
	"testing"
)

func TestNewTopic(t *testing.T) {
	re := regexp.MustCompile(`^affichaw(-[a-hjkmnp-z2-9]{4}){3}$`)
	seen := map[string]bool{}
	for range 1000 {
		tp := NewTopic()
		if !re.MatchString(tp) {
			t.Fatalf("bad topic %q", tp)
		}
		if seen[tp] {
			t.Fatalf("duplicate topic %q", tp)
		}
		seen[tp] = true
	}
}
