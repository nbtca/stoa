package main

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/pion/rtp"
)

func TestCameraDemand(t *testing.T) {
	var camera cameraUpload
	check := func(low, high bool) {
		t.Helper()
		if camera.layers[0].paused.Load() == low || camera.layers[1].paused.Load() == high {
			t.Fatalf("want low active %t and high active %t", low, high)
		}
	}
	check(true, true)
	camera.update("screen", []bool{false, false})
	camera.update("camera", []bool{false})
	check(true, true)
	if camera.told.Load() {
		t.Fatal("invalid demand counted as camera feedback")
	}
	camera.update("camera", []bool{true, false})
	check(true, false)
	camera.update("camera", []bool{false, false})
	check(false, false)
	camera.update("camera", []bool{true, true})
	check(true, true)
	if !camera.told.Load() {
		t.Fatal("missing camera feedback")
	}
}

func TestResumeCamera(t *testing.T) {
	var layer cameraEncoding
	var seq []uint16
	var timestamps []uint32
	var picture []byte
	var key []bool
	video := videoSource{
		frameBytes: lowBitrate / 8 / fps, layer: &layer,
		write: func(pkt *rtp.Packet) error {
			seq = append(seq, pkt.SequenceNumber)
			if pkt.Payload[0]&0x10 != 0 {
				timestamps = append(timestamps, pkt.Timestamp)
				picture = append(picture, pkt.Payload[3])
				key = append(key, pkt.Payload[4]&1 == 0)
			}
			return nil
		},
	}
	start := time.Now()
	for i := range 5 {
		layer.paused.Store(i == 2 || i == 3)
		if err := video.frame(start.Add(time.Duration(i) * (time.Second / fps))); err != nil {
			t.Fatal(err)
		}
	}
	if len(timestamps) != 3 || !key[0] || key[1] || !key[2] {
		t.Fatalf("keyframes = %v, want [true false true]", key)
	}
	if timestamps[2]-timestamps[1] != 3*90000/fps || picture[2] != picture[1]+1 {
		t.Fatalf("timestamps = %v, picture IDs = %v", timestamps, picture)
	}
	for i, n := range seq {
		if int(n) != i {
			t.Fatalf("packet %d has sequence number %d", i, n)
		}
	}
}

func TestCameraPublishersExcludeWarmup(t *testing.T) {
	stats := []*counters{{}, {}}
	stats[0].upload.layers[1].sent.Store(true)
	takeCameraPublishers(stats)
	for _, c := range stats {
		c.upload.layers[0].sent.Store(true)
	}
	stats[1].upload.layers[1].sent.Store(true)
	if got := takeCameraPublishers(stats); got != [2]int{2, 1} {
		t.Fatalf("camera publishers = %v, want two low and one high", got)
	}
	if got := takeCameraPublishers(stats); got != [2]int{} {
		t.Fatalf("inactive publishers counted again: %v", got)
	}
}

func TestFailedFrameDoesNotCountAsAnUpload(t *testing.T) {
	var layer cameraEncoding
	video := videoSource{
		frameBytes: lowBitrate / 8 / fps, layer: &layer,
		write: func(pkt *rtp.Packet) error {
			if pkt.Marker {
				return io.ErrClosedPipe
			}
			return nil
		},
	}
	if err := video.frame(time.Now()); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("frame error = %v, want a closed pipe", err)
	}
	if layer.sent.Load() {
		t.Fatal("partial frame counted as a camera upload")
	}
}
