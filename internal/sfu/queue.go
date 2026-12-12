package sfu

import "sync"

// queue is an unbounded FIFO of closures run on a single goroutine.
// Pushing never blocks, so two actors can post to each other without deadlocking.
type queue struct {
	mu     sync.Mutex
	items  []func()
	closed bool
	signal chan struct{}
}

func newQueue() *queue {
	return &queue{signal: make(chan struct{}, 1)}
}

// push schedules f and reports whether the queue accepted it.
func (q *queue) push(f func()) bool {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	q.items = append(q.items, f)
	q.mu.Unlock()
	q.wake()
	return true
}

// close rejects further pushes. run returns after draining what was already queued.
func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.wake()
}

func (q *queue) wake() {
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

func (q *queue) run() {
	for range q.signal {
		q.mu.Lock()
		items, closed := q.items, q.closed
		q.items = nil
		q.mu.Unlock()
		for _, f := range items {
			f()
		}
		if closed {
			return
		}
	}
}
