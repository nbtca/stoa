package sfu

import (
	"testing"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

var vp8Codec = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000}

func TestPickLayer(t *testing.T) {
	tests := []struct {
		want int
		live [numLayers]bool
		got  int
	}{
		{layerHigh, [numLayers]bool{true, true}, layerHigh},
		{layerHigh, [numLayers]bool{true, false}, layerLow},
		{layerLow, [numLayers]bool{false, true}, layerHigh},
		{layerLow, [numLayers]bool{false, false}, layerLow},
	}
	for _, tt := range tests {
		if got := pickLayer(tt.want, tt.live); got != tt.got {
			t.Errorf("pickLayer(%d, %v) = %d, want %d", tt.want, tt.live, got, tt.got)
		}
	}
}

type packetSink struct{ seqs []uint16 }

func (s *packetSink) WriteRTP(h *rtp.Header, _ []byte) (int, error) {
	s.seqs = append(s.seqs, h.SequenceNumber)
	return 0, nil
}

func (s *packetSink) Write(b []byte) (int, error) { return len(b), nil }

func vp8Key(pid uint16) (*vp8Descriptor, []byte) {
	return &vp8Descriptor{pidAt: -1, tl0At: -1, pid: pid}, []byte{0x10, 0x00}
}

// A subscriber that asks for the high layer while only the low layer arrives, as with a
// publisher without simulcast, must get the low layer instead of nothing.
func TestDownTrackFallsBackToLiveLayer(t *testing.T) {
	sink := &packetSink{}
	d := newDownTrack("v", "s", vp8Codec, layerLow)
	d.stream = sink
	d.setLayer(layerHigh)
	vp8, payload := vp8Key(1)
	onlyLow := [numLayers]bool{true, false}
	if _, err := d.write(layerLow, &rtp.Header{SequenceNumber: 10}, payload, vp8, true, onlyLow); err != nil {
		t.Fatal(err)
	}
	if len(sink.seqs) != 1 {
		t.Fatalf("packets sent with only the low layer live = %d, want 1", len(sink.seqs))
	}

	both := [numLayers]bool{true, true}
	waiting, _ := d.write(layerHigh, &rtp.Header{SequenceNumber: 500}, payload[:1], &vp8Descriptor{pidAt: -1, tl0At: -1}, false, both)
	if !waiting {
		t.Error("high layer became live, but the subscriber is not waiting for its keyframe")
	}
	if _, err := d.write(layerHigh, &rtp.Header{SequenceNumber: 501}, payload, vp8, true, both); err != nil {
		t.Fatal(err)
	}
	if got := sink.seqs[len(sink.seqs)-1]; len(sink.seqs) != 2 || got != 11 {
		t.Errorf("after the high layer's keyframe, sent %v, want the switch to continue at seq 11", sink.seqs)
	}
}
