package sfu

import (
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// Room is the set of participants that see and hear each other.
// All of its state belongs to the goroutine draining q.
type Room struct {
	name   string
	q      *queue
	peers  map[*participant]struct{}
	tracks map[*participant][]*forwardedTrack
}

func newRoom(name string) *Room {
	r := &Room{
		name:   name,
		q:      newQueue(),
		peers:  make(map[*participant]struct{}),
		tracks: make(map[*participant][]*forwardedTrack),
	}
	go r.q.run()
	return r
}

func (r *Room) stop() { r.q.close() }

func (r *Room) join(p *participant) {
	peers := make([]PeerInfo, 0, len(r.peers))
	for other := range r.peers {
		peers = append(peers, PeerInfo{ID: other.id, Name: other.name})
		other.q.push(func() { other.send(Message{Type: "peer-joined", ID: p.id, Name: p.name}) })
	}
	r.peers[p] = struct{}{}
	p.q.push(func() { p.send(Message{Type: "joined", ID: p.id, Room: r.name, Peers: peers}) })
	for _, fts := range r.tracks {
		for _, ft := range fts {
			p.q.push(func() { p.subscribe(ft) })
		}
	}
}

func (r *Room) leave(p *participant) {
	if _, ok := r.peers[p]; !ok {
		return
	}
	delete(r.peers, p)
	for _, ft := range r.tracks[p] {
		r.broadcast(p, func(other *participant) { other.unsubscribe(ft) })
	}
	delete(r.tracks, p)
	r.broadcast(p, func(other *participant) { other.send(Message{Type: "peer-left", ID: p.id}) })
}

func (r *Room) publish(ft *forwardedTrack) {
	if _, ok := r.peers[ft.owner]; !ok {
		return
	}
	r.tracks[ft.owner] = append(r.tracks[ft.owner], ft)
	r.broadcast(ft.owner, func(other *participant) { other.subscribe(ft) })
}

func (r *Room) unpublish(ft *forwardedTrack) {
	fts := r.tracks[ft.owner]
	for i, t := range fts {
		if t == ft {
			r.tracks[ft.owner] = append(fts[:i], fts[i+1:]...)
			r.broadcast(ft.owner, func(other *participant) { other.unsubscribe(ft) })
			return
		}
	}
}

func (r *Room) broadcast(except *participant, f func(*participant)) {
	for other := range r.peers {
		if other != except {
			other.q.push(func() { f(other) })
		}
	}
}

const keyframeInterval = 500 * time.Millisecond

// forwardedTrack relays one track from its publisher to every subscriber.
type forwardedTrack struct {
	owner   *participant
	remote  *webrtc.TrackRemote
	local   *webrtc.TrackLocalStaticRTP
	pub     *webrtc.PeerConnection
	lastPLI atomic.Int64
}

func (ft *forwardedTrack) forward() {
	buf := make([]byte, 1500)
	for {
		n, _, err := ft.remote.Read(buf)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.Debug("track read ended", "peer", ft.owner.id, "track", ft.remote.ID(), "err", err)
			}
			return
		}
		// Write fails only for subscribers whose connection is closing; the rest still get the packet.
		_, _ = ft.local.Write(buf[:n])
	}
}

// requestKeyframe asks the publisher for a keyframe, at most once per keyframeInterval.
func (ft *forwardedTrack) requestKeyframe() {
	if ft.remote.Kind() != webrtc.RTPCodecTypeVideo {
		return
	}
	now := time.Now().UnixNano()
	last := ft.lastPLI.Load()
	if now-last < int64(keyframeInterval) || !ft.lastPLI.CompareAndSwap(last, now) {
		return
	}
	pli := &rtcp.PictureLossIndication{MediaSSRC: uint32(ft.remote.SSRC())}
	if err := ft.pub.WriteRTCP([]rtcp.Packet{pli}); err != nil {
		slog.Debug("send PLI", "peer", ft.owner.id, "err", err)
	}
}

// readFeedback drains RTCP from one subscriber and relays keyframe requests upstream.
func (ft *forwardedTrack) readFeedback(sender *webrtc.RTPSender) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, pkt := range pkts {
			switch pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				ft.requestKeyframe()
			}
		}
	}
}
