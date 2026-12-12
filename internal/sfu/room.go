package sfu

// Room is the set of participants that see and hear each other.
// All of its state belongs to the goroutine draining q.
type Room struct {
	name   string
	q      *queue
	peers  map[*participant]struct{}
	tracks map[*participant][]*track
}

func newRoom(name string) *Room {
	r := &Room{
		name:   name,
		q:      newQueue(),
		peers:  make(map[*participant]struct{}),
		tracks: make(map[*participant][]*track),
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

func (r *Room) broadcast(except *participant, f func(*participant)) {
	for other := range r.peers {
		if other != except {
			other.q.push(func() { f(other) })
		}
	}
}
