package sfu

import (
	"sync"
	"time"
)

// throttle runs an action at most once per interval. A request inside the interval is
// deferred to its end instead of dropped, and requests made while one is deferred merge into it.
type throttle struct {
	mu      sync.Mutex
	last    time.Time
	pending bool
}

func (th *throttle) request(interval time.Duration, action func()) {
	th.mu.Lock()
	if th.pending {
		th.mu.Unlock()
		return
	}
	wait := interval - time.Since(th.last)
	if wait > 0 {
		th.pending = true
		th.mu.Unlock()
		time.AfterFunc(wait, func() {
			th.mu.Lock()
			th.pending = false
			th.mu.Unlock()
			th.request(interval, action)
		})
		return
	}
	th.last = time.Now()
	th.mu.Unlock()
	action()
}
