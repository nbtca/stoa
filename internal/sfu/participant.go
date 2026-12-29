package sfu

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
)

const (
	writeTimeout = 5 * time.Second
	// layerSettle is how long after publishing a track the server first tells the
	// publisher which layers anyone receives.
	layerSettle = 2 * time.Second
	// maxTracks bounds what one participant can publish: camera, microphone, and screen share with audio.
	maxTracks = 4
	// maxCloseReason is the room left for a reason in a WebSocket close frame (RFC 6455 section 5.5).
	maxCloseReason = 123
	// chatBurst and chatInterval let a participant send 10 chat messages at once,
	// then one per second, so one client cannot fill everyone's signalling queue.
	chatBurst    = 10
	chatInterval = time.Second
)

// A client that does not answer a ping within pingTimeout is disconnected, so a lost
// connection frees its place in the room within pingInterval plus pingTimeout.
const (
	pingInterval = 15 * time.Second
	pingTimeout  = 15 * time.Second
)

// participant is one WebSocket client with a publish and a subscribe peer connection.
// All fields after q belong to the goroutine draining q.
type participant struct {
	id     string
	name   string
	srv    *Server
	ws     *websocket.Conn
	out    chan []byte
	cancel context.CancelFunc
	q      *queue
	// failed makes sure only the first failure sends a close frame.
	failed atomic.Bool
	// closing is closed once the close handshake for a failure has finished.
	closing chan struct{}
	admit   func(room string) (Admission, error)
	access  Admission
	// resume is the secret a reconnecting client presents to take over this session.
	resume string

	room *Room
	pub  *webrtc.PeerConnection
	sub  *webrtc.PeerConnection
	// published holds this participant's tracks by track ID, so later simulcast
	// encodings join the track their first encoding created.
	published map[string]*track
	// sources is what the latest publisher offer said each track captures.
	sources map[string]string
	// subs holds what this participant receives, by source track.
	subs map[*track]subscription
	// negotiating is true from sending a subscriber offer until its answer arrives.
	negotiating bool
	// renegotiate records track changes made while an offer was outstanding.
	renegotiate bool
	closed      bool
	chatTokens  tokens
	// joinedAt is when the participant joined a room, zero before.
	joinedAt  time.Time
	stats     traffic
	bandwidth bandwidth
}

func serveParticipant(readCtx context.Context, srv *Server, ws *websocket.Conn, admit func(room string) (Admission, error)) {
	// Cancelling the context passed to ws.Read closes the TCP connection at once, before
	// a close frame can go out. So reads use readCtx, and ending the session cancels only ctx.
	ctx, cancel := context.WithCancel(readCtx)
	p := &participant{
		id:        rand.Text()[:12],
		srv:       srv,
		ws:        ws,
		out:       make(chan []byte, 256),
		cancel:    cancel,
		q:         newQueue(),
		published: make(map[string]*track),
		subs:      make(map[*track]subscription),
		closing:   make(chan struct{}),
		admit:     admit,
		resume:    rand.Text(),
	}
	p.stats.rembKbps.Store(-1)
	go p.q.run()
	go p.writeLoop(ctx)
	go func() {
		<-ctx.Done()
		// fail closes the connection itself after sending its reason. Any other end, such
		// as a failed peer connection, must close it here, or ws.Read below keeps waiting
		// on a client that may be gone.
		if !p.failed.Load() {
			_ = ws.CloseNow()
		}
	}()
	defer func() {
		cancel()
		p.q.push(p.close)
		p.q.close()
		if p.failed.Load() {
			<-p.closing
		}
		_ = ws.CloseNow()
	}()

	for {
		_, data, err := ws.Read(readCtx)
		if err != nil {
			if websocket.CloseStatus(err) == -1 && !errors.Is(err, context.Canceled) {
				slog.Debug("websocket read", "peer", p.id, "err", err)
			}
			return
		}
		m, err := parseClientMessage(data)
		// Wait for each message to be handled before reading the next, so a client
		// that writes faster than the server handles messages is slowed by TCP flow control
		// instead of growing the queue.
		handled := make(chan struct{})
		if !p.q.push(func() {
			defer close(handled)
			if err != nil {
				p.send(Message{Type: "error", Error: err.Error()})
				return
			}
			p.handle(m)
		}) {
			return
		}
		select {
		case <-handled:
		case <-ctx.Done():
			return
		}
	}
}

func (p *participant) writeLoop(ctx context.Context) {
	ping := time.NewTicker(p.srv.pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			pctx, done := context.WithTimeout(ctx, p.srv.pingTimeout)
			err := p.ws.Ping(pctx)
			done()
			if err != nil {
				slog.Info("client stopped answering pings", "peer", p.id, "err", err)
				p.cancel()
				return
			}
		case data := <-p.out:
			// Cancelling a context during ws.Write closes the TCP connection, which would
			// drop the close frame fail sends. So the write is bounded only by its timeout.
			wctx, done := context.WithTimeout(context.Background(), writeTimeout)
			err := p.ws.Write(wctx, websocket.MessageText, data)
			done()
			if err != nil {
				p.cancel()
				return
			}
		}
	}
}

// send queues m for the client. A client that falls 256 messages behind is disconnected.
func (p *participant) send(m Message) {
	if p.closed {
		return
	}
	data, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	select {
	case p.out <- data:
	default:
		slog.Info("signalling queue full, disconnecting", "peer", p.id)
		p.cancel()
	}
}

// fail ends the session and sends err to the client as the close reason.
func (p *participant) fail(err error) {
	slog.Info("participant failed", "peer", p.id, "err", err)
	reason := err.Error()
	if len(reason) > maxCloseReason {
		reason = strings.ToValidUTF8(reason[:maxCloseReason], "")
	}
	if !p.failed.CompareAndSwap(false, true) {
		return
	}
	p.cancel()
	// Close sends the frame and waits up to 5 s for the client's reply, which ends ws.Read.
	go func() {
		defer close(p.closing)
		_ = p.ws.Close(websocket.StatusPolicyViolation, reason)
	}()
}

func (p *participant) handle(m Message) {
	if p.closed {
		return
	}
	switch m.Type {
	case "join":
		p.join(m)
	case "offer":
		p.handleOffer(m.SDP, m.Sources)
	case "answer":
		p.handleAnswer(m.SDP)
	case "layer":
		p.setLayer(m.ID, m.Track, *m.Layer, m.Priority)
	case "chat":
		p.chat(m.Text)
	case "hand":
		p.setHand(*m.Hand)
	case "state":
		p.setState(mediaState{micOff: *m.MicOff, cameraOff: *m.CameraOff})
	case "mute", "remove", "end", "stop-share":
		p.moderate(m.Type, m.ID)
	}
}

func (p *participant) chat(text string) {
	if p.room == nil {
		p.send(Message{Type: "error", Error: "join before sending chat"})
		return
	}
	if !p.chatTokens.take(time.Now(), chatBurst, chatInterval) {
		p.send(Message{Type: "error", Error: "chat messages are being sent too fast"})
		return
	}
	room := p.room
	room.q.push(func() { room.chat(p, text) })
}

// moderate asks the room to mute or remove the participant named by target, or to end
// the meeting. Only moderators may.
func (p *participant) moderate(action, target string) {
	if p.room == nil || !p.access.Moderator {
		p.send(Message{Type: "error", Error: "only the room's moderator can do that"})
		return
	}
	room := p.room
	room.q.push(func() { room.moderate(p, action, target) })
}

// removed ends this participant's session with a reason the client shows.
func (p *participant) removed(reason string) {
	if p.closed {
		return
	}
	p.fail(errors.New(reason))
}

func (p *participant) setHand(raised bool) {
	if p.room == nil {
		p.send(Message{Type: "error", Error: "join before raising a hand"})
		return
	}
	room := p.room
	room.q.push(func() { room.setHand(p, raised) })
}

// setState tells the room whether this participant's microphone and camera are on.
func (p *participant) setState(st mediaState) {
	if p.room == nil {
		p.send(Message{Type: "error", Error: "join before sending state"})
		return
	}
	room := p.room
	room.q.push(func() { room.setState(p, st) })
}

// subscription is one track this participant receives.
type subscription struct {
	down       *downTrack
	sender     *webrtc.RTPSender
	requested  int
	hasRequest bool
	priority   string
}

func (p *participant) join(m Message) {
	if p.room != nil {
		p.send(Message{Type: "error", Error: "already joined"})
		return
	}
	access, err := p.admit(m.Room)
	if errors.Is(err, ErrNoRoom) {
		p.fail(errors.New("this room does not exist"))
		return
	}
	if err != nil {
		p.fail(err)
		return
	}
	p.access = access
	if p.pub, err = p.newPeerConnection(targetPub); err != nil {
		p.fail(err)
		return
	}
	if p.sub, err = p.newPeerConnection(targetSub); err != nil {
		p.fail(err)
		return
	}
	p.pub.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		p.q.push(func() { p.onTrack(remote) })
	})
	p.name = m.Name
	if access.Name != "" {
		p.name = access.Name
	}
	p.joinedAt = time.Now()
	p.room = p.srv.acquire(m.Room, access.Recording)
	st := mediaState{micOff: m.MicOff != nil && *m.MicOff, cameraOff: m.CameraOff != nil && *m.CameraOff}
	p.room.q.push(func() { p.room.join(p, m.Resume, st) })
}

func (p *participant) newPeerConnection(target string) (*webrtc.PeerConnection, error) {
	api := p.srv.subAPI
	if target == targetPub {
		api = p.srv.pubAPI
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed {
			slog.Info("peer connection failed", "peer", p.id, "target", target)
			p.cancel()
		}
	})
	return pc, nil
}

func (p *participant) handleOffer(sdp string, sources map[string]string) {
	if p.pub == nil {
		p.send(Message{Type: "error", Error: "join before sending an offer"})
		return
	}
	if p.room != nil {
		if holder, ok := p.room.setScreen(p, sharesScreen(sources)); !ok {
			p.send(Message{Type: "share-denied", Name: holder})
			return
		}
	}
	p.sources = sources
	if err := p.pub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		p.fail(err)
		return
	}
	answer, err := p.pub.CreateAnswer(nil)
	if err != nil {
		p.fail(err)
		return
	}
	local, err := gatheredDescription(p.pub, answer)
	if err != nil {
		p.fail(err)
		return
	}
	p.send(Message{Type: "answer", Target: targetPub, SDP: local.SDP})
}

func (p *participant) handleAnswer(sdp string) {
	if !p.negotiating {
		p.send(Message{Type: "error", Error: "no subscriber offer is outstanding"})
		return
	}
	if err := p.sub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		p.fail(err)
		return
	}
	p.negotiating = false
	if p.renegotiate {
		p.renegotiate = false
		p.offer()
	}
}

// gatheredDescription sets desc as the local description and returns it with every ICE candidate included.
// The server listens on one UDP and one TCP port with host candidates only, so gathering finishes immediately.
func gatheredDescription(pc *webrtc.PeerConnection, desc webrtc.SessionDescription) (*webrtc.SessionDescription, error) {
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(desc); err != nil {
		return nil, err
	}
	<-done
	return pc.LocalDescription(), nil
}

func (p *participant) onTrack(remote *webrtc.TrackRemote) {
	if p.closed {
		return
	}
	layer, ok := ridLayer(remote.RID())
	if !ok {
		p.fail(fmt.Errorf("unknown simulcast rid %q", remote.RID()))
		return
	}
	t, existing := p.published[remote.ID()]
	if !existing {
		if len(p.published) == maxTracks {
			p.fail(fmt.Errorf("a participant can publish at most %d tracks", maxTracks))
			return
		}
		source, ok := p.sources[remote.ID()]
		if !ok {
			source = sourceMicrophone
			if remote.Kind() == webrtc.RTPCodecTypeVideo {
				source = sourceCamera
			}
		}
		t = &track{
			owner:  p,
			id:     remote.ID(),
			kind:   remote.Kind(),
			source: source,
			codec:  remote.Codec().RTPCodecCapability,
			pub:    p.pub,
			stats:  &p.stats,
		}
		p.published[t.id] = t
	}
	t.addLayer(layer, remote)
	var sink Sink
	if !existing && t.kind == webrtc.RTPCodecTypeAudio && p.room.recording && p.srv.record != nil {
		var err error
		sink, err = p.srv.record(TrackInfo{
			Room:    p.room.name,
			Meeting: p.room.meeting,
			Track:   t.id,
			Source:  t.source,
			User:    p.access.User,
			Name:    p.name,
		})
		if err != nil {
			// A recording that cannot start must not stop the meeting.
			slog.Error("start recording", "room", p.room.name, "peer", p.id, "err", err)
		}
	}
	go func() {
		t.forward(layer, remote, sink)
		if sink != nil {
			if err := sink.Close(); err != nil {
				slog.Error("finish recording", "room", p.room.name, "peer", p.id, "err", err)
			}
		}
		if layer == layerLow {
			p.q.push(func() { delete(p.published, t.id) })
			p.room.q.push(func() { p.room.unpublish(t) })
		}
	}()
	if !existing {
		p.room.q.push(func() { p.room.publish(t) })
		// Someone alone in a room, or whom nobody watches, need not send video. Waiting
		// lets the people already there subscribe first, so their video does not stop
		// and start again.
		time.AfterFunc(layerSettle, t.demandChanged)
	}
}

func (p *participant) subscribe(t *track) {
	if p.closed {
		return
	}
	if _, ok := p.subs[t]; ok {
		return
	}
	// Start everyone on the low layer; the client asks for more once it knows the tile size.
	d := newDownTrack(t.id, streamID(t.owner.id, t.source), t.codec, layerLow, t.retransmitRings(), &p.stats)
	sender, err := p.sub.AddTrack(d)
	if err != nil {
		p.fail(err)
		return
	}
	p.subs[t] = subscription{down: d, sender: sender}
	t.addDown(d)
	go t.readFeedback(d, sender, p)
	p.offer()
}

func (p *participant) unsubscribe(t *track) {
	sub, ok := p.subs[t]
	if !ok || p.closed {
		return
	}
	delete(p.subs, t)
	t.removeDown(sub.down)
	if p.bandwidth.budget > 0 && t.kind == webrtc.RTPCodecTypeVideo {
		p.allocate(false)
	}
	if err := p.sub.RemoveTrack(sub.sender); err != nil {
		p.fail(err)
		return
	}
	p.offer()
}

// setLayer switches the simulcast layer this participant receives for one track.
// Unknown tracks are ignored, because the track may have ended while the request was in flight.
func (p *participant) setLayer(owner, trackID string, layer int, priority string) {
	for t, sub := range p.subs {
		if t.owner.id == owner && t.id == trackID && t.kind == webrtc.RTPCodecTypeVideo {
			if sub.hasRequest && sub.requested == layer && sub.priority == priority {
				return
			}
			sub.requested, sub.priority, sub.hasRequest = layer, priority, true
			p.subs[t] = sub
			if p.bandwidth.budget > 0 {
				p.allocate(false)
			} else {
				sub.apply(t, layer)
			}
			return
		}
	}
}

// sendLayers tells this participant's client which layers of its track t anyone
// receives, when that changed since it was last told.
func (p *participant) sendLayers(t *track) {
	if p.closed {
		return
	}
	on := t.demand()
	if t.toldLayers && on == t.sentLayers {
		return
	}
	t.sentLayers, t.toldLayers = on, true
	p.send(Message{Type: "layers", Track: t.id, Layers: on[:]})
}

// offer sends a new subscriber offer, or defers it until the outstanding one is answered.
func (p *participant) offer() {
	if p.negotiating {
		p.renegotiate = true
		return
	}
	offer, err := p.sub.CreateOffer(nil)
	if err != nil {
		p.fail(err)
		return
	}
	local, err := gatheredDescription(p.sub, offer)
	if err != nil {
		p.fail(err)
		return
	}
	p.negotiating = true
	p.send(Message{Type: "offer", Target: targetSub, SDP: local.SDP})
}

func (p *participant) close() {
	if p.closed {
		return
	}
	p.closed = true
	if p.room != nil {
		p.logSession()
	}
	for t, sub := range p.subs {
		t.removeDown(sub.down)
	}
	clear(p.subs)
	if p.room != nil {
		room := p.room
		room.q.push(func() {
			room.leave(p)
			p.srv.release(room)
		})
	}
	for _, pc := range []*webrtc.PeerConnection{p.pub, p.sub} {
		if pc != nil {
			if err := pc.Close(); err != nil {
				slog.Debug("close peer connection", "peer", p.id, "err", err)
			}
		}
	}
}
