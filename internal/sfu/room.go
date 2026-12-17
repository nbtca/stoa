package sfu

import (
	"crypto/rand"
	"crypto/subtle"
	"strings"
	"sync"
	"time"
)

// Room is the set of participants that see and hear each other. A Room lives from the
// first participant joining to the last one leaving, which is one meeting.
// All of its state after q belongs to the goroutine draining q.
type Room struct {
	name string
	// meeting and recording never change after newRoom.
	meeting   string
	recording bool
	q         *queue
	peers     map[*participant]struct{}
	tracks    map[*participant][]*track
	hands     map[*participant]struct{}
	media     map[*participant]mediaState

	// share guards sharer and sharerName. Unlike the rest of the room, a participant reads
	// them from its own goroutine while handling an offer, so a second screen share is
	// refused before the offer is applied.
	share      sync.Mutex
	sharer     *participant
	sharerName string
}

// mediaState is what a participant has turned off. The zero value is both on.
type mediaState struct {
	micOff, cameraOff bool
}

func newRoom(name string, recording bool) *Room {
	r := &Room{
		name:      name,
		meeting:   time.Now().UTC().Format("20060102T150405Z") + "-" + strings.ToLower(rand.Text()[:4]),
		recording: recording,
		q:         newQueue(),
		peers:     make(map[*participant]struct{}),
		tracks:    make(map[*participant][]*track),
		hands:     make(map[*participant]struct{}),
		media:     make(map[*participant]mediaState),
	}
	go r.q.run()
	return r
}

func (r *Room) stop() { r.q.close() }

func (r *Room) info(p *participant) PeerInfo {
	_, hand := r.hands[p]
	st := r.media[p]
	return PeerInfo{
		ID: p.id, Name: p.name, Hand: hand, Verified: p.access.User != "", Moderator: p.access.Moderator,
		MicOff: st.micOff, CameraOff: st.cameraOff,
	}
}

// join adds p to the room. If resume is the secret of a participant already in the room,
// that participant leaves first.
func (r *Room) join(p *participant, resume string, st mediaState) {
	if resume != "" {
		for old := range r.peers {
			if subtle.ConstantTimeCompare([]byte(old.resume), []byte(resume)) == 1 {
				r.leave(old)
				old.q.push(func() { old.removed(reasonReplaced) })
				break
			}
		}
	}
	r.media[p] = st
	peers := make([]PeerInfo, 0, len(r.peers))
	self := r.info(p)
	for other := range r.peers {
		peers = append(peers, r.info(other))
		other.q.push(func() { other.send(Message{Type: "peer-joined", ID: p.id, Name: p.name, Peer: &self}) })
	}
	r.peers[p] = struct{}{}
	p.q.push(func() {
		p.send(Message{
			Type: "joined", ID: p.id, Room: r.name, Peers: peers, Self: &self,
			Recording: r.recording, Resume: p.resume,
		})
	})
	for _, ts := range r.tracks {
		for _, t := range ts {
			p.q.push(func() { p.subscribe(t) })
		}
	}
}

func (r *Room) leave(p *participant) {
	if _, ok := r.peers[p]; !ok {
		return
	}
	delete(r.peers, p)
	delete(r.hands, p)
	delete(r.media, p)
	r.setScreen(p, false)
	for _, t := range r.tracks[p] {
		r.broadcast(p, func(other *participant) { other.unsubscribe(t) })
	}
	delete(r.tracks, p)
	r.broadcast(p, func(other *participant) { other.send(Message{Type: "peer-left", ID: p.id}) })
}

func (r *Room) publish(t *track) {
	if _, ok := r.peers[t.owner]; !ok {
		return
	}
	r.tracks[t.owner] = append(r.tracks[t.owner], t)
	r.broadcast(t.owner, func(other *participant) { other.subscribe(t) })
}

func (r *Room) unpublish(t *track) {
	ts := r.tracks[t.owner]
	for i, x := range ts {
		if x == t {
			r.tracks[t.owner] = append(ts[:i], ts[i+1:]...)
			r.broadcast(t.owner, func(other *participant) { other.unsubscribe(t) })
			return
		}
	}
}

// chat sends text from p to everyone in the room, p included, so all see one order.
func (r *Room) chat(p *participant, text string) {
	if _, ok := r.peers[p]; !ok {
		return
	}
	r.broadcast(nil, func(other *participant) {
		other.send(Message{Type: "chat", ID: p.id, Name: p.name, Text: text})
	})
}

func (r *Room) setHand(p *participant, raised bool) {
	if _, ok := r.peers[p]; !ok {
		return
	}
	_, was := r.hands[p]
	if was == raised {
		return
	}
	if raised {
		r.hands[p] = struct{}{}
	} else {
		delete(r.hands, p)
	}
	r.broadcast(nil, func(other *participant) {
		other.send(Message{Type: "hand", ID: p.id, Hand: &raised})
	})
}

// setState records what p has turned off and tells everyone else.
func (r *Room) setState(p *participant, st mediaState) {
	if _, ok := r.peers[p]; !ok || r.media[p] == st {
		return
	}
	r.media[p] = st
	r.broadcast(p, func(other *participant) {
		other.send(Message{Type: "state", ID: p.id, MicOff: &st.micOff, CameraOff: &st.cameraOff})
	})
}

// Close reasons for moderation. Clients match on them to show a message, so they are fixed.
const (
	reasonRemoved = "removed by the moderator"
	reasonEnded   = "the moderator ended the meeting"
	// reasonReplaced ends a session whose client reconnected with its resume secret.
	reasonReplaced = "replaced by a new connection"
)

func (r *Room) moderate(by *participant, action, target string) {
	if _, ok := r.peers[by]; !ok {
		return
	}
	if action == "end" {
		r.broadcast(nil, func(other *participant) { other.removed(reasonEnded) })
		return
	}
	if action == "stop-share" {
		// Like mute, this asks the sharer's client to stop; the name goes with it so the
		// person knows who did it.
		r.share.Lock()
		holder := r.sharer
		r.share.Unlock()
		if holder != nil {
			holder.q.push(func() { holder.send(Message{Type: "stop-share", ID: by.id, Name: by.name}) })
		}
		return
	}
	for other := range r.peers {
		if other.id != target {
			continue
		}
		switch action {
		case "mute":
			// Muting asks the client to turn its microphone off; the person can turn it
			// back on, as in other meeting apps.
			other.q.push(func() { other.send(Message{Type: "mute", ID: by.id, Name: by.name}) })
		case "remove":
			if other != by {
				other.q.push(func() { other.removed(reasonRemoved) })
			}
		}
		return
	}
}

func (r *Room) broadcast(except *participant, f func(*participant)) {
	for other := range r.peers {
		if other != except {
			other.q.push(func() { f(other) })
		}
	}
}

// sharesScreen is whether an offer's sources include a screen or its sound.
func sharesScreen(sources map[string]string) bool {
	for _, source := range sources {
		if source == sourceScreen || source == sourceScreenAudio {
			return true
		}
	}
	return false
}

// setScreen records whether p shares a screen. Only one participant at a time may, so the
// room sends a single screen stream to everyone, which is what lets that stream use a
// high bit rate. When someone else already shares, it returns that person's name and false.
// Leaving the room, or an offer without screen sources, gives the share up.
func (r *Room) setScreen(p *participant, want bool) (holder string, ok bool) {
	r.share.Lock()
	defer r.share.Unlock()
	if !want {
		if r.sharer == p {
			r.sharer, r.sharerName = nil, ""
		}
		return "", true
	}
	if r.sharer != nil && r.sharer != p {
		return r.sharerName, false
	}
	r.sharer, r.sharerName = p, p.name
	return "", true
}
