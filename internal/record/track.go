package record

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"time"
)

// Track writes the Opus payloads of one RTP stream to an Ogg file.
//
// Packets may arrive late or out of order. Track holds up to reorderWindow packets and
// writes them in sequence order, filling gaps with empty frames so the file's timeline
// matches the RTP timestamps. A gap longer than maxGap, such as a muted microphone
// that stopped sending, is filled the same way, so the file stays aligned with wall time.
type Track struct {
	f     *os.File
	w     *bufio.Writer
	ogg   oggStream
	start time.Time

	started bool
	nextSeq uint16
	nextTS  uint32 // RTP timestamp the next packet in sequence should carry
	granule uint64
	prev    []byte
	pending map[uint16]pendingPacket
}

type pendingPacket struct {
	ts      uint32
	payload []byte
}

const (
	// reorderWindow is how many packets past a missing one Track waits before giving
	// up on it: 320 ms at 20 ms per packet, longer than a NACK round trip.
	reorderWindow = 16
	// maxGap is the longest silence written as concealment frames in one go. Longer
	// gaps, which only a stream that stops sending produces, are capped to keep a
	// clock jump from writing hours of frames.
	maxGap = 10 * time.Minute
)

// Create starts a recording at path. comments are KEY=value tags stored in the file.
func Create(path string, start time.Time, comments ...string) (*Track, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	w := bufio.NewWriterSize(f, 32<<10)
	t := &Track{
		f:       f,
		w:       w,
		ogg:     oggStream{w: w, serial: uint32(start.UnixNano())},
		start:   start,
		pending: make(map[uint16]pendingPacket),
	}
	comments = append(comments, "STOA_START="+start.UTC().Format(time.RFC3339Nano))
	if err := t.ogg.page(opusHead(2), pageBOS, 0); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := t.ogg.page(opusTags(comments...), 0, 0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return t, nil
}

// Write adds one RTP packet's Opus payload. It keeps payload, so the caller must not reuse it.
func (t *Track) Write(seq uint16, ts uint32, payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	if _, err := opusSamples(payload); err != nil {
		return nil
	}
	if !t.started {
		t.started = true
		t.nextSeq, t.nextTS = seq, ts
	}
	if int16(seq-t.nextSeq) < 0 {
		return nil // already written, or given up on
	}
	if _, ok := t.pending[seq]; ok {
		return nil
	}
	t.pending[seq] = pendingPacket{ts: ts, payload: payload}
	return t.drain(false)
}

// drain writes pending packets in order. With force, or once a packet reorderWindow
// ahead of a missing one is waiting, it skips the missing ones.
func (t *Track) drain(force bool) error {
	for len(t.pending) > 0 {
		p, ok := t.pending[t.nextSeq]
		if !ok {
			if !force && !t.waitedLongEnough() {
				return nil
			}
			t.nextSeq = t.earliestPending()
			continue
		}
		delete(t.pending, t.nextSeq)
		if err := t.writePacket(p); err != nil {
			return err
		}
		t.nextSeq++
	}
	return nil
}

func (t *Track) waitedLongEnough() bool {
	for seq := range t.pending {
		if int16(seq-t.nextSeq) >= reorderWindow {
			return true
		}
	}
	return false
}

func (t *Track) earliestPending() uint16 {
	first, found := uint16(0), false
	for seq := range t.pending {
		if !found || int16(seq-first) < 0 {
			first, found = seq, true
		}
	}
	return first
}

func (t *Track) writePacket(p pendingPacket) error {
	if gap := int32(p.ts - t.nextTS); gap > 0 && t.prev != nil {
		samples := min(int64(gap), int64(maxGap/time.Second)*48000)
		for _, fill := range opusGap(t.prev, int(samples)) {
			if err := t.page(fill); err != nil {
				return err
			}
		}
	} else if gap < 0 {
		return nil // overlaps audio already written
	}
	if err := t.page(p.payload); err != nil {
		return err
	}
	t.prev = p.payload
	n, _ := opusSamples(p.payload)
	t.nextTS = p.ts + uint32(n)
	return nil
}

func (t *Track) page(packet []byte) error {
	n, err := opusSamples(packet)
	if err != nil {
		return err
	}
	t.granule += uint64(n)
	return t.ogg.page(packet, 0, t.granule)
}

// Close writes what is still pending, ends the stream, and syncs the file to disk.
func (t *Track) Close() error {
	err := t.drain(true)
	if err == nil {
		// RFC 7845 requires an end-of-stream page; an empty frame of the last
		// configuration keeps the granule position exact.
		last := []byte{celt2_5ms<<3 | 3, 0}
		if t.prev != nil {
			last = []byte{t.prev[0]&^3 | 3, 0}
		}
		err = t.ogg.page(last, pageEOS, t.granule)
	}
	err = errors.Join(err, t.w.Flush(), t.f.Sync(), t.f.Close())
	if err != nil {
		return fmt.Errorf("finish recording %s: %w", t.f.Name(), err)
	}
	return nil
}
