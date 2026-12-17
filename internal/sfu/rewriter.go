package sfu

// rewriter turns packets from several source streams, one at a time, into a single
// outgoing stream with continuous sequence numbers, timestamps, and VP8 PictureIDs.
// A switch to another source takes effect at that source's next keyframe.
type rewriter struct {
	started bool
	// src is the source being forwarded and target the one to switch to.
	src, target int
	// resync is set while forwarding is paused. The next keyframe of target restarts it,
	// numbered to follow the last packet sent, so the subscriber sees no gap to ask about.
	resync bool
	// startSeq is the source sequence number of the keyframe src started at. Older
	// packets of src are dropped: they cannot be decoded, and after a switch their
	// rewritten numbers would collide with packets the previous source already sent.
	startSeq uint16

	// Offsets added to the current source's values to get outgoing values. seqOff applies
	// from the latest skip on; skips holds the earlier sequence offsets.
	seqOff, pidOff uint16
	skips          []seqSkip
	// srcSeq is the newest source sequence number seen from src.
	srcSeq uint16
	tsOff  uint32
	tl0Off uint8

	// The last values sent, used to continue numbering after a switch. sent is false until one exists.
	sent    bool
	lastSeq uint16
	lastTS  uint32
	lastPID uint16
	lastTL0 uint8
	// frameTicks is the RTP clock advance assumed between the last frame sent and the
	// first frame of a new source.
	frameTicks uint32
}

// seqSkip records that source packets from seq on are numbered with off added.
type seqSkip struct {
	seq, off uint16
}

// maxSkips bounds the skip history. Packets older than the oldest entry are dropped.
const maxSkips = 64

// out is the rewritten header for one packet.
type out struct {
	seq uint16
	ts  uint32
	pid uint16
	tl0 uint8
}

// next reports whether a packet from source src should be sent and, if so, its rewritten values.
// It accepts only packets whose source is the current one, or the target at a keyframe.
func (w *rewriter) next(src int, seq uint16, ts uint32, d *vp8Descriptor, keyframe bool) (out, bool) {
	if w.resync {
		if src != w.target || !keyframe {
			return out{}, false
		}
		w.resync = false
		w.switchTo(src, seq, ts, d)
	} else if src == w.target && src != w.src && keyframe {
		w.switchTo(src, seq, ts, d)
	} else if !w.started {
		if !keyframe || src != w.target {
			return out{}, false
		}
		w.started = true
		w.src = src
		w.startSeq = seq
		w.srcSeq = seq
	} else if src != w.src || int16(seq-w.startSeq) < 0 {
		return out{}, false
	}
	seqOff, ok := w.offsetAt(seq)
	if !ok {
		return out{}, false
	}
	if int16(seq-w.srcSeq) > 0 {
		w.srcSeq = seq
	}

	o := out{
		seq: seq + seqOff,
		ts:  ts + w.tsOff,
	}
	if d != nil {
		o.pid = (d.pid + w.pidOff) & pidMask(d.pidLong)
		o.tl0 = d.tl0 + w.tl0Off
	}
	if !w.sent || int16(o.seq-w.lastSeq) > 0 {
		if w.sent && o.ts != w.lastTS {
			w.frameTicks = o.ts - w.lastTS
		}
		w.sent = true
		w.lastSeq, w.lastTS = o.seq, o.ts
		w.lastPID, w.lastTL0 = o.pid, o.tl0
	}
	return o, true
}

// offsetAt returns the sequence offset for source packet seq, and false if seq is older
// than the skip history covers.
func (w *rewriter) offsetAt(seq uint16) (uint16, bool) {
	off := w.seqOff
	for i := len(w.skips) - 1; i >= 0; i-- {
		s := w.skips[i]
		if int16(seq-s.seq) >= 0 {
			return off, true
		}
		off = s.off
	}
	if len(w.skips) == maxSkips {
		return 0, false
	}
	return off, true
}

// skip records that source packet seq of src is not forwarded, such as a padding-only
// packet, so the outgoing sequence numbers stay without a gap.
func (w *rewriter) skip(src int, seq uint16) {
	if !w.started || src != w.src || int16(seq-w.srcSeq) <= 0 {
		return
	}
	w.srcSeq = seq
	if n := len(w.skips); n > 0 && w.skips[n-1].seq == seq {
		// The previous packet was skipped too, so extend that entry.
		w.skips[n-1].seq = seq + 1
		w.seqOff--
		return
	}
	if len(w.skips) == maxSkips {
		w.skips = append(w.skips[:0], w.skips[1:]...)
	}
	w.skips = append(w.skips, seqSkip{seq: seq + 1, off: w.seqOff})
	w.seqOff--
}

// switchTo makes src the current source, numbering its packets to follow the last one sent.
func (w *rewriter) switchTo(src int, seq uint16, ts uint32, d *vp8Descriptor) {
	ticks := w.frameTicks
	if ticks == 0 || ticks > 90000 {
		ticks = 3000 // one frame at 30 fps on the 90 kHz video clock
	}
	w.started = true
	w.src = src
	w.startSeq = seq
	w.srcSeq = seq
	w.skips = w.skips[:0]
	if !w.sent {
		return
	}
	w.seqOff = w.lastSeq + 1 - seq
	w.tsOff = w.lastTS + ticks - ts
	if d != nil {
		w.pidOff = w.lastPID + 1 - d.pid
		w.tl0Off = w.lastTL0 + 1 - d.tl0
	}
}
