package sfu

import (
	"sync/atomic"
	"testing"
	"time"
)

// A subscriber that joins just after another one still needs its keyframe, so a
// request inside the interval must run later rather than be dropped.
func TestThrottleDefersInsteadOfDropping(t *testing.T) {
	var th throttle
	var runs atomic.Int32
	action := func() { runs.Add(1) }
	const interval = 50 * time.Millisecond

	th.request(interval, action)
	th.request(interval, action)
	th.request(interval, action)
	if got := runs.Load(); got != 1 {
		t.Fatalf("runs right after three requests = %d, want 1", got)
	}

	deadline := time.Now().Add(time.Second)
	for runs.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("runs after the interval = %d, want 2 (the two deferred requests merged)", got)
	}
	time.Sleep(2 * interval)
	if got := runs.Load(); got != 2 {
		t.Errorf("runs with no new requests = %d, want 2", got)
	}
}
