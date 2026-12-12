package sfu

import (
	"testing"
	"time"
)

func TestTokensAllowBurstThenRate(t *testing.T) {
	var b tokens
	start := time.Unix(1000, 0)
	for i := range 3 {
		if !b.take(start, 3, time.Second) {
			t.Fatalf("take %d of a full bucket of 3 = false, want true", i+1)
		}
	}
	if b.take(start, 3, time.Second) {
		t.Fatal("take from an empty bucket = true, want false")
	}
	if b.take(start.Add(999*time.Millisecond), 3, time.Second) {
		t.Fatal("take 999 ms later = true, want false before one interval passes")
	}
	if !b.take(start.Add(time.Second), 3, time.Second) {
		t.Fatal("take one interval later = false, want true")
	}
}

func TestTokensRefillStopsAtBurst(t *testing.T) {
	var b tokens
	start := time.Unix(1000, 0)
	b.take(start, 2, time.Second)
	later := start.Add(time.Hour)
	got := 0
	for b.take(later, 2, time.Second) {
		got++
	}
	if got != 2 {
		t.Errorf("tokens after an idle hour = %d, want the burst of 2", got)
	}
}
