package sfu

import (
	"cmp"
	"slices"
	"time"

	"github.com/pion/webrtc/v4"
)

// Each encoding has one reader. Publish only complete samples and keep the
// last cost while nobody asks the publisher for this encoding.
type layerRate struct {
	start, bytes int64
}

func (r *layerRate) add(now int64, size int) int64 {
	elapsed := now - r.start
	if elapsed >= int64(time.Second) {
		bytes := r.bytes
		r.start, r.bytes = now, int64(size)
		if elapsed < int64(2*time.Second) {
			return bytes * 8 * int64(time.Millisecond) / elapsed
		}
		return 0
	}
	r.bytes += int64(size)
	return 0
}

// The subscriber's queue owns the budget. Zero leaves tile requests unchanged.
type bandwidth struct {
	last             time.Time
	packets, lost256 uint64
	budget, estimate int64
	beforeProbe      int64
	healthy, delayed int
	rttSum, baseRTT  time.Duration
	rttCount         int64
}

func (p *participant) adjust(now time.Time) {
	b, s := &p.bandwidth, &p.stats
	if p.closed || now.Sub(b.last) < time.Second {
		return
	}
	packets, lost := s.reportedPackets-b.packets, s.lost256-b.lost256
	if packets == 0 {
		return
	}
	b.last, b.packets, b.lost256 = now, s.reportedPackets, s.lost256
	var queued bool
	if samples := s.rttCount - b.rttCount; samples > 0 {
		rtt := (s.rttSum - b.rttSum) / time.Duration(samples)
		b.rttSum, b.rttCount = s.rttSum, s.rttCount
		// Follow a lasting change of route without treating a queue as
		// the new baseline as soon as it forms.
		if b.baseRTT == 0 {
			b.baseRTT = rtt
		}
		b.baseRTT = min(rtt, b.baseRTT+5*time.Millisecond)
		queued = rtt > b.baseRTT+50*time.Millisecond
	}
	if queued {
		b.delayed++
	} else {
		b.delayed = 0
	}
	// Pion delivers RR and REMB on different readers. A matching REMB
	// can arrive after the RR timestamp but before the queue drains.
	age := time.Duration(now.UnixNano() - s.rembAt.Load()).Abs()
	if estimate := s.rembKbps.Load(); estimate >= 0 && age < 3*time.Second {
		// A low initial REMB is common even on an uncongested link.
		fell := estimate*100 < b.estimate*85
		if fell || estimate > b.estimate {
			b.estimate = estimate
		}
		congested := lost*100 >= packets*256*5 || (fell && (lost > 0 || queued))
		if congested || (b.budget > 0 && b.delayed >= 2) {
			b.healthy, b.delayed = 0, 0
			// REMB can still reflect the lower sending rate. Undo just the
			// probe unless delay or a falling estimate also signals congestion.
			if b.beforeProbe > 0 && !fell && !queued {
				estimate = b.beforeProbe
			} else if b.budget > 0 {
				estimate = min(estimate, b.budget*4/5)
			}
			b.budget = max(1, estimate)
			p.allocate(false)
			return
		}
	}
	if b.budget == 0 {
		return
	}
	if lost*100 > packets*256 || queued {
		b.healthy = 0
		return
	}
	b.healthy++
	if b.healthy >= 4 {
		// REMB follows the traffic we send. Try one more layer even when
		// the estimate is still low, or the high encoding can stay off.
		b.healthy = 0
		p.allocate(true)
	}
}

func (s subscription) apply(t *track, layer int) {
	if s.down.wanted() != layer {
		s.down.setLayer(layer)
		t.demandChanged()
	}
}

type camera struct {
	track *track
	sub   subscription
	layer int
	cost  [numLayers]int64
}

func priority(s string) int {
	switch s {
	case "pinned":
		return 2
	case "speaker":
		return 1
	default:
		return 0
	}
}

func (p *participant) allocate(probe bool) {
	b := &p.bandwidth
	b.beforeProbe = 0
	var cameras []camera
	var used int64
	for t, sub := range p.subs {
		if t.kind != webrtc.RTPCodecTypeVideo {
			continue
		}
		low := t.kbps[layerLow].Load()
		// A new viewer needs the first frame to identify the track.
		if !sub.hasRequest || sub.requested == layerPaused || t.source == sourceScreen {
			sub.apply(t, sub.requested)
			if sub.requested != layerPaused {
				used += low
			}
			continue
		}
		c := camera{track: t, sub: sub, layer: layerPaused, cost: [numLayers]int64{low, max(low, t.kbps[layerHigh].Load())}}
		if probe {
			c.layer = sub.down.wanted()
			if c.layer >= layerLow {
				used += c.cost[c.layer]
			}
		}
		cameras = append(cameras, c)
	}
	slices.SortFunc(cameras, func(a, b camera) int {
		if order := cmp.Compare(priority(b.sub.priority), priority(a.sub.priority)); order != 0 {
			return order
		}
		if order := cmp.Compare(a.sub.down.streamID, b.sub.down.streamID); order != 0 {
			return order
		}
		return cmp.Compare(a.track.id, b.track.id)
	})
	// Keep the first camera live for feedback. Fill the grid at low
	// resolution before spending the remaining budget on upgrades.
	for layer := layerLow; layer <= layerHigh; layer++ {
		for i := range cameras {
			c := &cameras[i]
			if c.sub.requested < layer || c.layer != layer-1 {
				continue
			}
			cost := c.cost[layer]
			if layer == layerHigh {
				cost -= c.cost[layerLow]
			}
			if probe {
				c.sub.apply(c.track, layer)
				b.beforeProbe, b.budget = used, max(1, used+cost)
				return
			}
			if (i == 0 && layer == layerLow) || used+cost <= b.budget {
				used += cost
				c.layer = layer
			}
		}
	}
	limited := false
	for _, c := range cameras {
		c.sub.apply(c.track, c.layer)
		limited = limited || c.layer < c.sub.requested
	}
	if !limited {
		b.budget = 0
	}
}
