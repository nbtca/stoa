package sfu

import (
	"bytes"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/rtcp"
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
	d := newDownTrack("v", "s", vp8Codec, layerLow, nil, nil)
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

type recordedPacket struct {
	hdr     rtp.Header
	payload []byte
}

type recordingStream struct{ pkts []recordedPacket }

func (s *recordingStream) WriteRTP(h *rtp.Header, b []byte) (int, error) {
	s.pkts = append(s.pkts, recordedPacket{*h, bytes.Clone(b)})
	return len(b), nil
}

func (s *recordingStream) Write(b []byte) (int, error) { return len(b), nil }

// A subscriber that reports a packet lost must get it again exactly as first sent,
// rewritten sequence number and PictureID included, from the track's shared buffer.
func TestDownTrackResendsLostPacket(t *testing.T) {
	var rings [numLayers]packetRing
	sink := &recordingStream{}
	d := newDownTrack("v", "s", vp8Codec, layerLow, &rings, &traffic{})
	d.stream = sink
	both := [numLayers]bool{true, true}
	// X=1 S=1, I=1 with a long PictureID, then P=0: a keyframe.
	send := func(layer int, seq uint16, pid uint16, key bool) {
		payload := []byte{0x90, 0x80, 0x80 | byte(pid>>8), byte(pid), 0x01}
		if key {
			payload[4] = 0x00
		}
		vp8, keyframe, _ := parseVP8(payload)
		rings[layer].add(seq, false, payload)
		if _, err := d.write(layer, &rtp.Header{SequenceNumber: seq, Timestamp: uint32(seq) * 3000}, payload, &vp8, keyframe, both); err != nil {
			t.Fatal(err)
		}
	}
	send(layerLow, 100, 7, true)
	send(layerLow, 101, 8, false)
	// Switch to the high layer, so its packets are renumbered to follow the low layer's.
	d.setLayer(layerHigh)
	send(layerHigh, 5000, 900, true)
	send(layerHigh, 5001, 901, false)
	if len(sink.pkts) != 4 {
		t.Fatalf("sent %d packets, want 4", len(sink.pkts))
	}
	lost := sink.pkts[3]

	d.resend([]rtcp.NackPair{{PacketID: lost.hdr.SequenceNumber}})
	if len(sink.pkts) != 5 {
		t.Fatalf("after a NACK, sent %d packets, want 5", len(sink.pkts))
	}
	again := sink.pkts[4]
	if again.hdr.SequenceNumber != lost.hdr.SequenceNumber || again.hdr.Timestamp != lost.hdr.Timestamp {
		t.Errorf("resent seq %d ts %d, want seq %d ts %d", again.hdr.SequenceNumber, again.hdr.Timestamp, lost.hdr.SequenceNumber, lost.hdr.Timestamp)
	}
	if !bytes.Equal(again.payload, lost.payload) {
		t.Errorf("resent payload %x, want %x", again.payload, lost.payload)
	}

	// A second NACK crossing the first on the wire must not send the packet twice.
	d.resend([]rtcp.NackPair{{PacketID: lost.hdr.SequenceNumber}})
	if len(sink.pkts) != 5 {
		t.Errorf("a repeated NACK right away resent the packet again")
	}

	// A packet no longer in the buffer is not resent.
	for seq := uint16(102); seq < 102+ringSize; seq++ {
		rings[layerLow].add(seq, false, []byte{0x10, 0x01})
	}
	d.resend([]rtcp.NackPair{{PacketID: sink.pkts[1].hdr.SequenceNumber}})
	if len(sink.pkts) != 5 {
		t.Errorf("resent a packet older than the buffer holds")
	}
}

func TestDownTrackLimitsResendsPerPacket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var rings [numLayers]packetRing
		sink := &packetSink{}
		d := newDownTrack("v", "s", vp8Codec, layerLow, &rings, nil)
		d.stream = sink
		send := func(seq uint16) {
			t.Helper()
			vp8, payload := vp8Key(seq)
			rings[layerLow].add(seq, true, payload)
			live := [numLayers]bool{true, false}
			if _, err := d.write(layerLow, &rtp.Header{SequenceNumber: seq}, payload, vp8, true, live); err != nil {
				t.Fatal(err)
			}
		}
		send(1)
		for range 5 {
			time.Sleep(100 * time.Millisecond)
			d.resend([]rtcp.NackPair{{PacketID: 1}})
		}
		// A new packet in the same ring slot must still be recoverable.
		send(1 + ringSize)
		d.resend([]rtcp.NackPair{{PacketID: 1 + ringSize}})
		want := []uint16{1, 1, 1, 1, 1 + ringSize, 1 + ringSize}
		if !slices.Equal(sink.seqs, want) {
			t.Errorf("sent %v, want %v", sink.seqs, want)
		}
	})
}

// A paused subscriber gets no video. On resuming it waits for a keyframe, and the
// numbering continues right after the last packet sent, so it asks for nothing resent.
func TestDownTrackPausesAndResumesAtKeyframe(t *testing.T) {
	sink := &packetSink{}
	d := newDownTrack("v", "s", vp8Codec, layerLow, nil, nil)
	d.stream = sink
	onlyLow := [numLayers]bool{true, false}
	key, payload := vp8Key(1)
	delta := &vp8Descriptor{pidAt: -1, tl0At: -1}
	write := func(seq uint16, keyframe bool) bool {
		vp8, p := delta, payload[:1]
		if keyframe {
			vp8, p = key, payload
		}
		waiting, err := d.write(layerLow, &rtp.Header{SequenceNumber: seq, Timestamp: uint32(seq) * 3000}, p, vp8, keyframe, onlyLow)
		if err != nil {
			t.Fatal(err)
		}
		return waiting
	}
	write(10, true)
	write(11, false)

	d.setLayer(layerPaused)
	if d.layer() != layerPaused {
		t.Fatalf("layer() = %d while paused, want %d", d.layer(), layerPaused)
	}
	for seq := uint16(12); seq < 40; seq++ {
		write(seq, seq == 20)
	}
	if len(sink.seqs) != 2 {
		t.Fatalf("sent %v while paused, want only the 2 packets before", sink.seqs)
	}

	d.setLayer(layerLow)
	if !write(40, false) {
		t.Error("a resumed subscriber is not waiting for a keyframe")
	}
	write(41, true)
	write(42, false)
	if want := []uint16{10, 11, 12, 13}; !slices.Equal(sink.seqs, want) {
		t.Errorf("sent %v, want %v: resuming must continue the numbering", sink.seqs, want)
	}
}

// The publisher must send the low layer while anyone watches, the high layer only while
// someone asks for it, and nothing when everyone has paused the track.
func TestTrackDemand(t *testing.T) {
	tr := &track{kind: webrtc.RTPCodecTypeVideo}
	a := newDownTrack("v", "s", vp8Codec, layerLow, nil, nil)
	b := newDownTrack("v", "s", vp8Codec, layerLow, nil, nil)
	tr.downs = []*downTrack{a, b}
	tests := []struct {
		a, b int
		want [numLayers]bool
	}{
		{layerLow, layerLow, [numLayers]bool{true, false}},
		{layerLow, layerHigh, [numLayers]bool{true, true}},
		{layerPaused, layerHigh, [numLayers]bool{true, true}},
		{layerPaused, layerPaused, [numLayers]bool{false, false}},
	}
	for _, tt := range tests {
		a.setLayer(tt.a)
		b.setLayer(tt.b)
		if got := tr.demand(); got != tt.want {
			t.Errorf("layers %d and %d: demand %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
	if got := (&track{kind: webrtc.RTPCodecTypeVideo}).demand(); got != [numLayers]bool{} {
		t.Errorf("a track nobody receives has demand %v, want none", got)
	}
}
