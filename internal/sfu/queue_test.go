package sfu

import (
	"slices"
	"testing"
	"time"
)

func TestQueueRunsInOrderAndDrainsOnClose(t *testing.T) {
	q := newQueue()
	var got []int
	for i := range 100 {
		q.push(func() { got = append(got, i) })
	}
	q.close()

	done := make(chan struct{})
	go func() {
		q.run()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("run did not return after close")
	}

	want := make([]int, 100)
	for i := range want {
		want[i] = i
	}
	if !slices.Equal(got, want) {
		t.Errorf("ran %v, want 0 through 99 in order", got)
	}
}

func TestQueueRejectsPushAfterClose(t *testing.T) {
	q := newQueue()
	q.close()
	if q.push(func() {}) {
		t.Error("push after close = true, want false")
	}
}

// Two actors posting to each other from inside their own handlers must not deadlock.
func TestQueuesCanPostToEachOther(t *testing.T) {
	a, b := newQueue(), newQueue()
	go a.run()
	go b.run()
	defer a.close()
	defer b.close()

	done := make(chan struct{})
	var ping func(n int, self, other *queue)
	ping = func(n int, self, other *queue) {
		if n == 0 {
			close(done)
			return
		}
		other.push(func() { ping(n-1, other, self) })
	}
	a.push(func() { ping(1000, a, b) })

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ping-pong between two queues did not finish")
	}
}
