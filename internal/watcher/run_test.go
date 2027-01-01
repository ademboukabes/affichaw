package watcher

import (
	"context"
	"io"
	"log"
	"testing"
	"time"
)

func TestWaitOnline(t *testing.T) {
	calls := 0
	w := &Watcher{
		Log:         log.New(io.Discard, "", 0),
		Online:      func() bool { calls++; return calls >= 3 },
		OfflinePoll: time.Millisecond,
	}
	if !w.waitOnline(context.Background()) {
		t.Fatal("waitOnline returned false")
	}
	if calls != 3 {
		t.Errorf("online checked %d times, want 3", calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.Online = func() bool { return false }
	if w.waitOnline(ctx) {
		t.Error("waitOnline must stop when ctx is cancelled")
	}
}
