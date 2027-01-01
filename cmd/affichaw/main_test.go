package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ademboukabes/affichaw/internal/progres"
)

func TestExitCode(t *testing.T) {
	bad := fmt.Errorf("login: %w", progres.ErrBadCredentials)
	cases := []struct {
		cmd  string
		err  error
		want int
	}{
		{"run", bad, 0},                   // service must not be restarted
		{"run", progres.ErrMFA, 0},        // same for 2FA
		{"run", errors.New("network"), 1}, // other failures: restart is fine
		{"", bad, 1},                      // interactive: plain error
	}
	for _, c := range cases {
		if got := exitCode(c.cmd, c.err); got != c.want {
			t.Errorf("exitCode(%q, %v) = %d, want %d", c.cmd, c.err, got, c.want)
		}
	}
}
