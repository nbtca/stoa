package record

import (
	"errors"
	"log/slog"
	"sync/atomic"
)

// sinkQueue is how many packets a Sink holds for its writer: 10 s of 20 ms packets.
const sinkQueue = 500

type packet struct {
	seq     uint16
	ts      uint32
	payload []byte
}

// Sink feeds a Track from the forwarding path without blocking it. Packets are written
// on the Sink's own goroutine; when the disk falls more than sinkQueue packets behind,
// newer packets are dropped and counted, and the file gets concealment in their place.
type Sink struct {
	track   *Track
	q       chan packet
	done    chan error
	dropped atomic.Int64
}

// NewSink starts writing to t.
func NewSink(t *Track) *Sink {
	s := &Sink{track: t, q: make(chan packet, sinkQueue), done: make(chan error, 1)}
	go s.run()
	return s
}

// Write queues one packet. It copies payload and never blocks.
func (s *Sink) Write(seq uint16, ts uint32, payload []byte) {
	select {
	case s.q <- packet{seq: seq, ts: ts, payload: append([]byte(nil), payload...)}:
	default:
		s.dropped.Add(1)
	}
}

func (s *Sink) run() {
	var err error
	for p := range s.q {
		if err == nil {
			err = s.track.Write(p.seq, p.ts, p.payload)
		}
	}
	s.done <- errors.Join(err, s.track.Close())
}

// Close writes what is queued, finishes the file, and returns the first error.
// Write must not be called after Close.
func (s *Sink) Close() error {
	close(s.q)
	err := <-s.done
	if n := s.dropped.Load(); n > 0 {
		slog.Warn("recording fell behind and dropped packets", "file", s.track.f.Name(), "packets", n)
	}
	return err
}
