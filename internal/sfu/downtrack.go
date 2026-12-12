package sfu

import (
	"errors"
	"sync"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

var errUnbound = errors.New("down track is not bound to a peer connection")

// downTrack is one subscriber's copy of a published track. It implements webrtc.TrackLocal
// so pion negotiates it, and writes packets straight to the stream pion binds it to.
type downTrack struct {
	id, streamID string
	codec        webrtc.RTPCodecCapability

	mu     sync.Mutex
	ssrc   uint32
	pt     uint8
	stream webrtc.TrackLocalWriter
	rw     rewriter
	// want is the layer the subscriber asked for; rw.target is the one being sent or
	// switched to, which differs while want has no packets.
	want int
	hdr  rtp.Header
	// payload holds a rewritten VP8 descriptor plus payload when PictureIDs change.
	payload [maxPayloadSize]byte
}

const maxPayloadSize = 1500

func newDownTrack(id, streamID string, codec webrtc.RTPCodecCapability, layer int) *downTrack {
	return &downTrack{id: id, streamID: streamID, codec: codec, want: layer, rw: rewriter{target: layer}}
}

func (d *downTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	for _, c := range ctx.CodecParameters() {
		if c.MimeType == d.codec.MimeType {
			d.mu.Lock()
			d.ssrc = uint32(ctx.SSRC())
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

// layer reports the layer this subscriber is receiving or switching to.
func (d *downTrack) layer() int {
	d.mu.Lock()
	defer d.mu.Unlock()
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
	d.rw.target = pickLayer(d.want, live)
	o, ok := d.rw.next(src, hdr.SequenceNumber, hdr.Timestamp, vp8, keyframe)
	waiting = src == d.rw.target && (!d.rw.started || d.rw.src != src)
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
	_, err = d.stream.WriteRTP(&d.hdr, payload)
	return waiting, err
}
