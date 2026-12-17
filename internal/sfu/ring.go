package sfu

import "sync"

// ringSize is how many packets of one received encoding are kept for retransmission.
// At the 1.2 Mbit/s camera layer that is about 2 s, longer than a retransmission stays useful.
const ringSize = 256

// packetRing keeps the latest packets of one received encoding, shared by every
// subscriber, so a retransmission needs no per-subscriber copy.
type packetRing struct {
	mu    sync.Mutex
	slots [ringSize]ringSlot
}

type ringSlot struct {
	valid   bool
	seq     uint16
	marker  bool
	payload []byte
}

func (r *packetRing) add(seq uint16, marker bool, payload []byte) {
	r.mu.Lock()
	s := &r.slots[seq%ringSize]
	s.valid, s.seq, s.marker = true, seq, marker
	s.payload = append(s.payload[:0], payload...)
	r.mu.Unlock()
}

// get copies the payload of packet seq into buf and returns it, or reports false when
// the packet is no longer kept.
func (r *packetRing) get(seq uint16, buf []byte) (payload []byte, marker, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &r.slots[seq%ringSize]
	if !s.valid || s.seq != seq {
		return nil, false, false
	}
	n := copy(buf, s.payload)
	return buf[:n], s.marker, true
}
