package main

import "testing"

func TestPinnedView(t *testing.T) {
	c := &counters{perTrack: map[string]*videoTrack{}}
	screen := c.video("share-screen", true, 2)
	first := c.video("first", false, 2)
	second := c.video("second", false, 2)
	third := c.video("third", false, 2)
	if got := screen.layer("pinned"); got != 0 {
		t.Fatalf("screen layer = %d, want the sole encoding", got)
	}
	if got := first.layer("pinned"); got != 1 {
		t.Fatalf("pinned layer = %d, want high", got)
	}
	if got := second.layer("pinned"); got != 0 {
		t.Fatalf("thumbnail layer = %d, want low", got)
	}
	if got := third.layer("pinned"); got != -1 {
		t.Fatalf("offscreen layer = %d, want paused", got)
	}
	if got := c.video("first", false, 2).layer("pinned"); got != 1 {
		t.Fatalf("replacement layer = %d, want high", got)
	}
}

func TestGridView(t *testing.T) {
	c := &counters{perTrack: map[string]*videoTrack{}}
	first := c.video("one", false, 0)
	second := c.video("two", false, 0)
	if first.layer("low") != 0 || second.layer("low") != 0 {
		t.Fatal("low grid must receive both low layers")
	}
	if first.layer("high") != 1 || second.layer("high") != 1 {
		t.Fatal("high grid must receive both high layers")
	}
}

func TestScreenHasOneEncoding(t *testing.T) {
	c := &counters{perTrack: map[string]*videoTrack{}}
	if got := c.video("share-screen", true, 1).layer("high"); got != 0 {
		t.Fatalf("screen layer = %d, want the sole encoding", got)
	}
}

func TestCameraRatesByRequestedLayer(t *testing.T) {
	c := &counters{perTrack: map[string]*videoTrack{}}
	first := c.video("one", false, 2)
	other := c.video("two", false, 2)
	hidden := c.video("three", false, 2)
	share := c.video("four-screen", true, 2)
	start := map[*videoTrack]int64{first: 50, other: 0, hidden: 0, share: 0}
	first.bytes.Store(300050)
	other.bytes.Store(40000)
	hidden.bytes.Store(250)
	rates := cameraRates(start, "pinned", 2)
	if len(rates[0]) != 1 || rates[0][0] != 1 {
		t.Fatalf("paused rates = %v, want [1] to reveal unwanted traffic", rates[0])
	}
	if len(rates[1]) != 1 || rates[1][0] != 160 {
		t.Fatalf("thumbnail rates = %v, want [160] without the screen", rates[1])
	}
	if len(rates[2]) != 1 || rates[2][0] != 1200 {
		t.Fatalf("pinned rates = %v, want [1200] without warmup", rates[2])
	}
}
