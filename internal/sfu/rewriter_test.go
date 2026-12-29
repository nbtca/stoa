package sfu

import "testing"

type pkt struct {
	src      int
	seq      uint16
	ts       uint32
	pid      uint16
	keyframe bool
}

func send(w *rewriter, p pkt) (out, bool) {
	d := &vp8Descriptor{pidAt: 0, pidLong: true, pid: p.pid, tl0At: -1}
	return w.next(p.src, p.seq, p.ts, d, p.keyframe)
}

func TestRewriterWaitsForKeyframe(t *testing.T) {
	w := &rewriter{target: 0}
	if _, ok := send(w, pkt{src: 0, seq: 10, ts: 1000, pid: 5}); ok {
		t.Error("interframe before the first keyframe was sent")
	}
	o, ok := send(w, pkt{src: 0, seq: 11, ts: 4000, pid: 6, keyframe: true})
	if !ok || o.seq != 11 || o.ts != 4000 || o.pid != 6 {
		t.Errorf("first keyframe = %+v %v, want seq 11 ts 4000 pid 6 sent unchanged", o, ok)
	}
}

func TestRewriterDropsOtherSources(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 1, ts: 0, keyframe: true})
	if _, ok := send(w, pkt{src: 1, seq: 900, ts: 50, keyframe: true}); ok {
		t.Error("packet from a source that is not the target was sent")
	}
}

// After a switch, the subscriber must see one continuous stream: the next sequence
// number, a later timestamp, and the next PictureID.
func TestRewriterSwitchIsContinuous(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 100, ts: 9000, pid: 40, keyframe: true})
	send(w, pkt{src: 0, seq: 101, ts: 12000, pid: 41})
	send(w, pkt{src: 0, seq: 102, ts: 12000, pid: 41})

	w.target = 1
	if _, ok := send(w, pkt{src: 1, seq: 7000, ts: 500000, pid: 900}); ok {
		t.Error("target interframe was sent before its keyframe")
	}
	if _, ok := send(w, pkt{src: 0, seq: 103, ts: 15000, pid: 42}); !ok {
		t.Error("old source stopped before the target sent a keyframe")
	}
	first, ok := send(w, pkt{src: 1, seq: 7001, ts: 503000, pid: 901, keyframe: true})
	if !ok {
		t.Fatal("target keyframe was not sent")
	}
	if first.seq != 104 {
		t.Errorf("first seq after switch = %d, want 104", first.seq)
	}
	if first.ts != 18000 {
		t.Errorf("first ts after switch = %d, want 18000 (15000 plus one 3000-tick frame)", first.ts)
	}
	if first.pid != 43 {
		t.Errorf("first pid after switch = %d, want 43", first.pid)
	}
	if _, ok := send(w, pkt{src: 0, seq: 104, ts: 18000, pid: 43}); ok {
		t.Error("old source was still sent after the switch")
	}
	next, _ := send(w, pkt{src: 1, seq: 7002, ts: 506000, pid: 902})
	if next.seq != 105 || next.ts != 21000 || next.pid != 44 {
		t.Errorf("packet after switch = %+v, want seq 105 ts 21000 pid 44", next)
	}
}

// A retransmitted older packet keeps its mapping and does not move the stream's position.
func TestRewriterOldPacketDoesNotRewind(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 10, ts: 0, keyframe: true})
	send(w, pkt{src: 0, seq: 12, ts: 3000})
	old, ok := send(w, pkt{src: 0, seq: 11, ts: 0})
	if !ok || old.seq != 11 {
		t.Errorf("late packet = %+v %v, want seq 11", old, ok)
	}
	w.target = 1
	first, _ := send(w, pkt{src: 1, seq: 500, ts: 0, keyframe: true})
	if first.seq != 13 {
		t.Errorf("seq after switch = %d, want 13 (following 12, not the late 11)", first.seq)
	}
}

func TestRewriterSequenceWraps(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 65535, ts: 0, keyframe: true})
	w.target = 1
	first, _ := send(w, pkt{src: 1, seq: 300, ts: 0, keyframe: true})
	if first.seq != 0 {
		t.Errorf("seq after 65535 = %d, want 0", first.seq)
	}
}

func TestRewriterLongStream(t *testing.T) {
	w := &rewriter{}
	for i := range 2 * 65536 {
		seq := uint16(i)
		o, ok := w.next(0, seq, uint32(i*960), nil, true)
		if !ok || o.seq != seq {
			t.Fatalf("audio packet %d = %+v %v, want seq %d", i, o, ok, seq)
		}
	}
}

func TestRewriterKeepsSkipAcrossWraps(t *testing.T) {
	w := &rewriter{}
	send(w, pkt{seq: 100, keyframe: true})
	w.target = 1
	send(w, pkt{src: 1, seq: 65534, keyframe: true})
	w.skip(1, 65535)
	for i := range 2 * 65536 {
		o, ok := send(w, pkt{src: 1, seq: uint16(i)})
		if want := uint16(102 + i); !ok || o.seq != want {
			t.Fatalf("video packet %d after padding = %+v %v, want seq %d", i, o, ok, want)
		}
	}
}

// A packet of the new source older than the keyframe it switched at would reuse numbers
// the old source already sent, so it must be dropped.
func TestRewriterDropsNewSourcePacketsFromBeforeSwitch(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 100, ts: 9000, pid: 40, keyframe: true})
	send(w, pkt{src: 0, seq: 101, ts: 12000, pid: 41})
	w.target = 1
	send(w, pkt{src: 1, seq: 7001, ts: 503000, pid: 901, keyframe: true})
	if o, ok := send(w, pkt{src: 1, seq: 7000, ts: 500000, pid: 900}); ok {
		t.Errorf("late packet 7000 after switching at 7001 was sent as %+v, want dropped", o)
	}
	if o, ok := send(w, pkt{src: 1, seq: 7002, ts: 506000, pid: 902}); !ok || o.seq != 103 {
		t.Errorf("packet after the switch = %+v %v, want seq 103", o, ok)
	}
}

// The same holds for the first keyframe: earlier packets of that source cannot be decoded.
func TestRewriterDropsPacketsFromBeforeStart(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 50, ts: 3000, keyframe: true})
	if o, ok := send(w, pkt{src: 0, seq: 49, ts: 0}); ok {
		t.Errorf("packet 49 from before the first keyframe 50 was sent as %+v, want dropped", o)
	}
}

// Padding packets are not forwarded, and the sequence numbers they used must not leave
// a gap that the subscriber would keep asking to be retransmitted.
func TestRewriterSkipLeavesNoGap(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 10, ts: 0, keyframe: true})
	w.skip(0, 11)
	w.skip(0, 12)
	o, ok := send(w, pkt{src: 0, seq: 13, ts: 3000})
	if !ok || o.seq != 11 {
		t.Errorf("packet after two skipped padding packets = %+v %v, want seq 11", o, ok)
	}
	w.skip(1, 900)
	w.skip(0, 9)
	if o, _ := send(w, pkt{src: 0, seq: 14, ts: 3000}); o.seq != 12 {
		t.Errorf("skips of another source or an old packet moved numbering: seq = %d, want 12", o.seq)
	}
}

// A retransmission of a packet from before a skip keeps the number it was first sent with.
func TestRewriterRetransmitBeforeSkipKeepsNumber(t *testing.T) {
	w := &rewriter{target: 0}
	send(w, pkt{src: 0, seq: 10, ts: 0, keyframe: true})
	send(w, pkt{src: 0, seq: 11, ts: 0})
	w.skip(0, 12)
	send(w, pkt{src: 0, seq: 13, ts: 3000})
	if o, ok := send(w, pkt{src: 0, seq: 11, ts: 0}); !ok || o.seq != 11 {
		t.Errorf("retransmitted 11 = %+v %v, want seq 11 as first sent", o, ok)
	}
}
