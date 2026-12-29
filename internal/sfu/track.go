package sfu

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const keyframeInterval = 500 * time.Millisecond

// layerTimeout is how long a layer may go without packets before subscribers that asked
// for it fall back to another layer. Chrome pauses its high encoding when bandwidth drops,
// and a publisher without simulcast never sends it.
const layerTimeout = time.Second

// Simulcast layers, lowest first. A publisher without simulcast sends only layer 0.
const (
	layerLow  = 0
	layerHigh = 1
	numLayers = 2
	// layerPaused is what a subscriber asks for to receive none of a track's video.
	layerPaused = -1
)

// ridLayer maps the rid of a simulcast encoding to its layer. The web client sends rids "l" and "h".
func ridLayer(rid string) (int, bool) {
	switch rid {
	case "", "l":
		return layerLow, true
	case "h":
		return layerHigh, true
	}
	return 0, false
}

// track is one published audio or video source, with up to numLayers simulcast encodings.
// Each encoding is read on its own goroutine and fanned out to every subscriber.
type track struct {
	owner  *participant
	id     string
	kind   webrtc.RTPCodecType
	source string
	codec  webrtc.RTPCodecCapability
	pub    *webrtc.PeerConnection
	// stats counts what the publisher sent.
	stats *traffic

	mu     sync.RWMutex
	layers [numLayers]*webrtc.TrackRemote
	// downs is replaced, never modified, so readers can range over a snapshot without the lock.
	downs []*downTrack

	// rings keeps each layer's latest packets for retransmission to any subscriber.
	rings [numLayers]packetRing

	// sentLayers is the demand last told to the publisher, owned by the owner's goroutine.
	sentLayers [numLayers]bool
	toldLayers bool

	pli [numLayers]throttle
	// lastPacket holds, per layer, the Unix nanoseconds of the latest packet read.
	lastPacket [numLayers]atomic.Int64
	kbps       [numLayers]atomic.Int64
}

// live reports which layers have sent a packet within layerTimeout of now.
func (t *track) live(now int64) [numLayers]bool {
	var l [numLayers]bool
	for i := range l {
		l[i] = now-t.lastPacket[i].Load() < int64(layerTimeout)
	}
	return l
}

// pickLayer returns want if it is live, otherwise the nearest live layer below it, then
// above it. With no live layer it returns want.
func pickLayer(want int, live [numLayers]bool) int {
	if live[want] {
		return want
	}
	for l := want - 1; l >= 0; l-- {
		if live[l] {
			return l
		}
	}
	for l := want + 1; l < numLayers; l++ {
		if live[l] {
			return l
		}
	}
	return want
}

// retransmitRings returns the retransmission buffers for subscribers of a video track, nil for audio.
func (t *track) retransmitRings() *[numLayers]packetRing {
	if t.kind != webrtc.RTPCodecTypeVideo {
		return nil
	}
	return &t.rings
}

func (t *track) addLayer(layer int, remote *webrtc.TrackRemote) {
	t.mu.Lock()
	t.layers[layer] = remote
	t.mu.Unlock()
}

func (t *track) addDown(d *downTrack) {
	t.mu.Lock()
	t.downs = append(t.downs[:len(t.downs):len(t.downs)], d)
	t.mu.Unlock()
	t.demandChanged()
}

// demand reports which layers some subscriber receives. The low layer stays on while
// anyone receives any, as the fallback when the high one stalls.
func (t *track) demand() [numLayers]bool {
	var on [numLayers]bool
	t.mu.RLock()
	downs := t.downs
	t.mu.RUnlock()
	for _, d := range downs {
		switch w := d.wanted(); {
		case w == layerPaused:
		case w >= layerLow:
			on[layerLow] = true
			on[w] = true
		}
	}
	return on
}

// demandChanged asks the publisher's goroutine to tell its client which layers to send.
func (t *track) demandChanged() {
	if t.kind != webrtc.RTPCodecTypeVideo {
		return
	}
	owner := t.owner
	owner.q.push(func() { owner.sendLayers(t) })
}

func (t *track) removeDown(d *downTrack) {
	t.mu.Lock()
	downs := make([]*downTrack, 0, len(t.downs))
	for _, x := range t.downs {
		if x != d {
			downs = append(downs, x)
		}
	}
	t.downs = downs
	t.mu.Unlock()
	t.demandChanged()
}

// forward reads one encoding until it ends and writes each packet to every subscriber,
// and to sink when it is not nil.
func (t *track) forward(layer int, remote *webrtc.TrackRemote, sink Sink) {
	buf := make([]byte, maxPayloadSize)
	var pkt rtp.Packet
	var rate layerRate
	video := t.kind == webrtc.RTPCodecTypeVideo
	for {
		n, _, err := remote.Read(buf)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.Debug("track read ended", "peer", t.owner.id, "track", t.id, "layer", layer, "err", err)
			}
			return
		}
		if err := pkt.Unmarshal(buf[:n]); err != nil {
			continue
		}
		var vp8 *vp8Descriptor
		// Every audio packet decodes on its own, so a subscriber can start at any of them.
		keyframe := !video
		ok := len(pkt.Payload) > 0
		if ok && video {
			var d vp8Descriptor
			d, keyframe, ok = parseVP8(pkt.Payload)
			vp8 = &d
		}
		now := time.Now().UnixNano()
		t.lastPacket[layer].Store(now)
		t.stats.receivedPackets.Add(1)
		t.stats.receivedBytes.Add(int64(n))
		totals.receivedBytes.Add(int64(n))
		live := t.live(now)
		t.mu.RLock()
		downs := t.downs
		t.mu.RUnlock()
		if ok && sink != nil {
			sink.Write(pkt.SequenceNumber, pkt.Timestamp, pkt.Payload)
		}
		if ok && video {
			if kbps := rate.add(now, len(pkt.Payload)); kbps > 0 {
				t.kbps[layer].Store(kbps)
			}
			t.rings[layer].add(pkt.SequenceNumber, pkt.Marker, pkt.Payload)
		}
		if !ok {
			// Padding-only packets probe bandwidth and carry no media.
			for _, d := range downs {
				d.skip(layer, pkt.SequenceNumber)
			}
			continue
		}
		waiting := false
		for _, d := range downs {
			// A write fails only while the subscriber's connection is closing.
			w, _ := d.write(layer, &pkt.Header, pkt.Payload, vp8, keyframe, live)
			waiting = waiting || w
		}
		// Keep asking until every subscriber that wants this layer has its keyframe.
		// Browsers ignore a request that comes right after a keyframe, and a subscriber
		// still receiving another layer has no reason to ask on its own.
		if waiting {
			t.requestKeyframe(layer)
		}
	}
}

// requestKeyframe asks the publisher for a keyframe on one layer, at most once per keyframeInterval.
func (t *track) requestKeyframe(layer int) {
	if t.kind != webrtc.RTPCodecTypeVideo || layer < 0 {
		return
	}
	t.pli[layer].request(keyframeInterval, func() { t.sendPLI(layer) })
}

func (t *track) sendPLI(layer int) {
	t.mu.RLock()
	remote := t.layers[layer]
	t.mu.RUnlock()
	if remote == nil {
		return
	}
	pli := &rtcp.PictureLossIndication{MediaSSRC: uint32(remote.SSRC())}
	if err := t.pub.WriteRTCP([]rtcp.Packet{pli}); err != nil {
		slog.Debug("send PLI", "peer", t.owner.id, "err", err)
	}
}

// readFeedback drains RTCP from one subscriber's sender, answers its NACKs, and relays
// keyframe requests for the layer that subscriber is receiving or waiting for.
func (t *track) readFeedback(d *downTrack, sender *webrtc.RTPSender, subscriber *participant) {
	buf := make([]byte, maxPayloadSize)
	for {
		n, attrs, err := sender.Read(buf)
		if err != nil {
			return
		}
		// Reuse the packets the report interceptor already decoded.
		pkts, err := attrs.GetRTCPPackets(buf[:n])
		if err != nil {
			slog.Debug("invalid subscriber RTCP", "err", err)
			continue
		}
		for _, pkt := range pkts {
			switch pkt := pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				t.requestKeyframe(d.layer())
			case *rtcp.TransportLayerNack:
				d.resend(pkt.Nacks)
			case *rtcp.ReceiverReport:
				if t.kind == webrtc.RTPCodecTypeVideo {
					// Queueing delay must not count towards the round trip.
					now := time.Now()
					subscriber.q.push(func() {
						d.noteReports(pkt.Reports, now)
						subscriber.adjust(now)
					})
				}
			case *rtcp.ReceiverEstimatedMaximumBitrate:
				d.noteREMB(pkt)
			}
		}
	}
}
