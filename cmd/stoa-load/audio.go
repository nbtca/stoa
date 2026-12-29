package main

import (
	"encoding/binary"
	"fmt"
	"sync/atomic"
	"time"
)

var (
	audioStart                  = time.Now()
	audioDelay                  delayHistogram
	audioSent, audioWriteErrors atomic.Int64
)

// The publishers and receivers in one room share a monotonic clock. Keep
// the Opus header and use the synthetic payload for the send time.
func stampAudio(payload []byte, elapsed time.Duration) {
	binary.BigEndian.PutUint64(payload[1:], uint64(elapsed)) //nolint:gosec // Time since process start.
}

const overflowMS = 1001

type delayHistogram [overflowMS + 1]atomic.Int64
type delaySample [overflowMS + 1]int64

func (h *delayHistogram) observe(payload []byte, elapsed time.Duration) {
	if len(payload) != audioBytes {
		return
	}
	sent := binary.BigEndian.Uint64(payload[1:])
	now := uint64(elapsed) //nolint:gosec // Time since process start.
	if sent == 0 || sent > now {
		return
	}
	const ms = uint64(time.Millisecond)
	bucket := (now - sent + ms - 1) / ms
	h[min(bucket, overflowMS)].Add(1)
}

func (h *delayHistogram) take() (s delaySample) {
	for i := range h {
		s[i] = h[i].Swap(0)
	}
	return s
}

func (s delaySample) percentile(p int64) string {
	var total, count int64
	for _, n := range s {
		total += n
	}
	if total == 0 {
		return "n/a"
	}
	for i, n := range s[:overflowMS] {
		count += n
		if count*100 >= total*p {
			return fmt.Sprintf("%d ms", i)
		}
	}
	return ">1000 ms"
}

func (c *counters) audio(id string) *atomic.Int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.microphones[id]; a != nil {
		return a
	}
	if c.microphones == nil {
		c.microphones = make(map[string]*atomic.Int64)
	}
	a := new(atomic.Int64)
	c.microphones[id] = a
	c.tracks.Add(1)
	return a
}

func watchAudio(stats []*counters) trackWatch {
	watch := make(trackWatch)
	for _, s := range stats {
		s.mu.Lock()
		for _, packets := range s.microphones {
			watch[packets] = packets.Load()
		}
		s.mu.Unlock()
	}
	return watch
}
