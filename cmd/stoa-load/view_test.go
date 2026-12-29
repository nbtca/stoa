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
