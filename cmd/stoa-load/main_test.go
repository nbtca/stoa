package main

import (
	"slices"
	"testing"
)

func TestSequenceGapsAcrossWrap(t *testing.T) {
	var gaps sequenceGaps
	got := []int64{
		gaps.add(65534), gaps.add(65533), gaps.add(1), gaps.add(65535),
		gaps.add(65535), gaps.add(0), gaps.add(2),
	}
	want := []int64{0, 0, 2, -1, 0, -1, 0}
	if !slices.Equal(got, want) {
		t.Errorf("changes in missing packets = %v, want %v", got, want)
	}
}

func TestSequenceGapsReplayWindow(t *testing.T) {
	var gaps sequenceGaps
	got := []int64{gaps.add(0), gaps.add(65), gaps.add(2), gaps.add(1)}
	if want := []int64{0, 64, -1, 0}; !slices.Equal(got, want) {
		t.Errorf("changes in missing packets = %v, want %v", got, want)
	}
}

func TestVideoReplacementKeepsPage(t *testing.T) {
	c := &counters{perTrack: map[string]*videoTrack{}}
	first := c.video("first", false, 2)
	screen := c.video("share-screen", true, 2)
	if next := c.video("first", false, 2); next != first || next.hidden {
		t.Fatal("a replacement track lost its place on the page")
	}
	if screen.hidden || c.video("second", false, 2).hidden || !c.video("third", false, 2).hidden {
		t.Fatal("expected two cameras and the shared screen")
	}
	if got := c.tracks.Load(); got != 4 {
		t.Errorf("received %d tracks, want 4", got)
	}
}

func TestVideoStalls(t *testing.T) {
	camera, screen := &videoTrack{}, &videoTrack{}
	screen.bytes.Add(1000)
	stats := []*counters{
		{perTrack: map[string]*videoTrack{"camera": camera, "paused": {hidden: true}}},
		{perTrack: map[string]*videoTrack{"share-screen": screen}},
	}
	watch := watchVideos(stats)
	camera.bytes.Add(500)
	if got := watch.sample(); got != 1 {
		t.Fatalf("stalled tracks = %d, want only the screen", got)
	}
	camera.bytes.Add(500)
	if got := watch.sample(); got != 0 {
		t.Fatalf("new stalls = %d, counted an ongoing stall twice", got)
	}
	screen.bytes.Add(1000)
	if got := watch.sample(); got != 1 {
		t.Fatalf("new stalls = %d, want only the camera", got)
	}
}
