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

// fakeClock advances by step on each call, and by jump on call number at.
func fakeClock(step, jump time.Duration, at int) func() time.Time {
	t, calls := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), 0
	return func() time.Time {
		calls++
		if calls == at {
			t = t.Add(jump)
		}
		t = t.Add(step)
		return t
	}
}

func TestSleepWall(t *testing.T) {
	ctx := context.Background()
	const tick = time.Millisecond

	// Normal: wakes at the deadline, no sleep detected.
	if woke, ok := sleepWall(ctx, 15*time.Minute, tick, fakeClock(30*time.Second, 0, 0)); woke || !ok {
		t.Errorf("normal wait: woke=%v ok=%v", woke, ok)
	}

	// Laptop slept 2 h during the wait: return right away with woke=true.
	if woke, ok := sleepWall(ctx, 15*time.Minute, tick, fakeClock(30*time.Second, 2*time.Hour, 4)); !woke || !ok {
		t.Errorf("after sleep: woke=%v ok=%v", woke, ok)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok := sleepWall(cctx, time.Hour, time.Hour, time.Now); ok {
		t.Error("cancelled ctx must return ok=false")
	}
}
