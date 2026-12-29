package sfu

import (
	"errors"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

var errUnbound = errors.New("down track is not bound to a peer connection")

// downTrack is one subscriber's copy of a published track. It implements webrtc.TrackLocal
// so pion negotiates it, and writes packets straight to the stream pion binds it to.
type downTrack struct {
	id, streamID string
	codec        webrtc.RTPCodecCapability

	mu         sync.Mutex
	ssrc       uint32
	pt         uint8
	lastReport uint32
	haveReport bool
	stream     webrtc.TrackLocalWriter
	rw         rewriter
	// want is the layer the subscriber asked for; rw.target is the one being sent or
	// switched to, which differs while want has no packets.
	want int
	hdr  rtp.Header
	// payload holds a rewritten VP8 descriptor plus payload when PictureIDs change.
	payload [maxPayloadSize]byte
	// rings holds the received packets of each layer for retransmission, nil for audio.
	rings *[numLayers]packetRing
	// stats counts what this subscriber was sent, shared by all its down tracks.
	stats *traffic
	// Only video needs the mapping from outgoing sequence number to source packet.
	sent *[ringSize]sentPacket
}

// sentPacket records how one outgoing packet was rewritten, so it can be sent again.
type sentPacket struct {
	src     int
	valid   bool
	retries uint8
	seq     uint16
	// srcSeq is the packet's sequence number in layer src.
	srcSeq uint16
	pid    uint16
	ts     uint32
	tl0    uint8
	// resent is the Unix nanoseconds of the latest retransmission.
	resent int64
}

const (
	// NACKs can cross on the wire or repeat until the packet leaves the ring.
	minResendGap = 20 * time.Millisecond
	maxResends   = 3
)

const maxPayloadSize = 1500

func newDownTrack(id, streamID string, codec webrtc.RTPCodecCapability, layer int, rings *[numLayers]packetRing, stats *traffic) *downTrack {
	d := &downTrack{id: id, streamID: streamID, codec: codec, want: layer, rw: rewriter{target: layer}, rings: rings, stats: stats}
	if rings != nil {
		d.sent = new([ringSize]sentPacket)
	}
	return d
}

func (d *downTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	for _, c := range ctx.CodecParameters() {
		if c.MimeType == d.codec.MimeType {
			d.mu.Lock()
			d.ssrc = uint32(ctx.SSRC())
			d.haveReport = false
			d.pt = uint8(c.PayloadType)
			d.stream = ctx.WriteStream()
			d.mu.Unlock()
			return c, nil
		}
	}
	return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
}

func (d *downTrack) Unbind(webrtc.TrackLocalContext) error {
	d.mu.Lock()
	d.stream = nil
	d.mu.Unlock()
	return nil
}

func (d *downTrack) ID() string       { return d.id }
func (d *downTrack) RID() string      { return "" }
func (d *downTrack) StreamID() string { return d.streamID }

func (d *downTrack) Kind() webrtc.RTPCodecType {
	if d.codec.MimeType == webrtc.MimeTypeOpus {
		return webrtc.RTPCodecTypeAudio
	}
	return webrtc.RTPCodecTypeVideo
}

// setLayer chooses the simulcast layer to forward. The switch happens at that layer's
// next keyframe, or at another layer's if this one is not being sent.
func (d *downTrack) setLayer(layer int) {
	d.mu.Lock()
	d.want = layer
	d.mu.Unlock()
}

// wanted reports the layer the subscriber asked for, or layerPaused.
func (d *downTrack) wanted() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.want
}

// layer reports the layer this subscriber is receiving or switching to, or layerPaused.
func (d *downTrack) layer() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.want == layerPaused {
		return layerPaused
	}
	return d.rw.target
}

// skip notes that packet seq of layer src is not forwarded, so no gap appears in its place.
func (d *downTrack) skip(src int, seq uint16) {
	d.mu.Lock()
	d.rw.skip(src, seq)
	d.mu.Unlock()
}

// write forwards one packet from simulcast layer src. hdr and payload belong to the caller
// and are not modified; vp8 is nil for audio. live marks the layers currently arriving.
// waiting reports that this subscriber needs a keyframe from layer src before it can switch to it.
func (d *downTrack) write(src int, hdr *rtp.Header, payload []byte, vp8 *vp8Descriptor, keyframe bool, live [numLayers]bool) (waiting bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stream == nil {
		return false, errUnbound
	}
	if d.want == layerPaused {
		d.rw.resync = true
		return false, nil
	}
	d.rw.target = pickLayer(d.want, live)
	o, ok := d.rw.next(src, hdr.SequenceNumber, hdr.Timestamp, vp8, keyframe)
	waiting = src == d.rw.target && (!d.rw.started || d.rw.resync || d.rw.src != src)
	if !ok {
		return waiting, nil
	}
	d.hdr = rtp.Header{
		Version:        2,
		Marker:         hdr.Marker,
		PayloadType:    d.pt,
		SequenceNumber: o.seq,
		Timestamp:      o.ts,
		SSRC:           d.ssrc,
	}
	if vp8 != nil && (vp8.pidAt >= 0 || vp8.tl0At >= 0) && (o.pid != vp8.pid || o.tl0 != vp8.tl0) {
		n := copy(d.payload[:], payload)
		vp8.rewrite(d.payload[:n], o.pid, o.tl0)
		payload = d.payload[:n]
	}
	if d.rings != nil {
		d.sent[o.seq%ringSize] = sentPacket{valid: true, src: src, seq: o.seq, srcSeq: hdr.SequenceNumber, ts: o.ts, pid: o.pid, tl0: o.tl0}
	}
	_, err = d.stream.WriteRTP(&d.hdr, payload)
	if d.stats != nil {
		d.stats.sentPackets.Add(1)
		d.stats.sentBytes.Add(int64(len(payload)))
	}
	totals.sentBytes.Add(int64(len(payload)))
	return waiting, err
}

// resend sends again the packets a subscriber reported lost, when they are still kept.
func (d *downTrack) resend(nacks []rtcp.NackPair) {
	if d.rings == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stream == nil {
		return
	}
	now := time.Now().UnixNano()
	for _, pair := range nacks {
		pair.Range(func(seq uint16) bool {
			s := &d.sent[seq%ringSize]
			if !s.valid || s.seq != seq || s.retries >= maxResends || now-s.resent < int64(minResendGap) {
				return true
			}
			payload, marker, ok := d.rings[s.src].get(s.srcSeq, d.payload[:])
			if !ok {
				return true
			}
			if vp8, _, ok := parseVP8(payload); ok {
				vp8.rewrite(payload, s.pid, s.tl0)
			}
			s.resent = now
			s.retries++
			if d.stats != nil {
				d.stats.resent.Add(1)
			}
			totals.resent.Add(1)
			d.hdr = rtp.Header{Version: 2, Marker: marker, PayloadType: d.pt, SequenceNumber: seq, Timestamp: s.ts, SSRC: d.ssrc}
			// A failed write means the connection is closing.
			_, _ = d.stream.WriteRTP(&d.hdr, payload)
			return true
		})
	}
}
