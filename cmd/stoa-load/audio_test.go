package main

import (
	"testing"
	"time"
)

func TestAudioDelay(t *testing.T) {
	var h delayHistogram
	data := make([]byte, audioBytes)
	stampAudio(data, 12*time.Second)
	h.observe(data, 14*time.Second)
	h.take()
	h.observe(data, 12*time.Second+100*time.Microsecond)
	h.observe(data, 12*time.Second+1100*time.Microsecond)
	h.observe(data, 12*time.Second+2*time.Millisecond)
	h.observe(data[:4], 13*time.Second)
	h.observe(data, time.Second)
	sample := h.take()
	if got := sample.percentile(50); got != "2 ms" {
		t.Fatalf("median delay = %q, want 2 ms", got)
	}
	if got := sample.percentile(95); got != "2 ms" {
		t.Fatalf("p95 = %q, want 2 ms without warmup", got)
	}
	if got := h.take().percentile(99); got != "n/a" {
		t.Fatalf("empty interval p99 = %q, want n/a", got)
	}
}

func TestAudioDelayTail(t *testing.T) {
	var h delayHistogram
	data := make([]byte, audioBytes)
	stampAudio(data, time.Second)
	for range 95 {
		h.observe(data, time.Second+time.Millisecond)
	}
	for range 5 {
		h.observe(data, 3*time.Second)
	}
	sample := h.take()
	if got := sample.percentile(95); got != "1 ms" {
		t.Fatalf("p95 = %q, want 1 ms", got)
	}
	if got := sample.percentile(99); got != ">1000 ms" {
		t.Fatalf("p99 = %q, want the overflow bucket", got)
	}
}

func TestAudioStalls(t *testing.T) {
	c := new(counters)
	live := c.audio("talker")
	paused := c.audio("silent")
	paused.Add(1)
	if c.audio("silent") != paused || c.tracks.Load() != 2 {
		t.Fatal("a replacement microphone must keep its counter")
	}
	watch := watchAudio([]*counters{c})
	live.Add(1)
	if got := watch.sample(); got != 1 {
		t.Fatalf("stalled audio tracks = %d, want only the silent microphone", got)
	}
	live.Add(1)
	if got := watch.sample(); got != 0 {
		t.Fatalf("counted %d new stalls while the same microphone was silent", got)
	}
}
