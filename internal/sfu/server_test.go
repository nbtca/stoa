package sfu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func newTestServer(t *testing.T) string {
	t.Helper()
	return newTestServerWith(t, func(*Server) {})
}

// newTestServerWith lets a test change the server before it handles any request.
func newTestServerWith(t *testing.T, change func(*Server)) string {
	t.Helper()
	srv, err := NewServer(Config{})
	if err != nil {
		t.Fatal(err)
	}
	change(srv)
	hs := httptest.NewServer(srv)
	t.Cleanup(func() {
		hs.Close()
		if err := srv.Close(); err != nil {
			t.Error(err)
		}
	})
	return "ws" + strings.TrimPrefix(hs.URL, "http")
}

func dial(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}

func write(t *testing.T, ctx context.Context, ws *websocket.Conn, m Message) {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, ctx context.Context, ws *websocket.Conn) Message {
	t.Helper()
	_, data, err := ws.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var m Message
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// A failure that ends the session must reach the client as the close reason.
func TestFatalErrorIsTheCloseReason(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws := dial(t, ctx, newTestServer(t))

	write(t, ctx, ws, Message{Type: "join", Room: "r", Name: "a"})
	if m := read(t, ctx, ws); m.Type != "joined" {
		t.Fatalf("first message type = %q, want joined", m.Type)
	}
	write(t, ctx, ws, Message{Type: "offer", Target: targetPub, SDP: "not an SDP"})

	_, _, err := ws.Read(ctx)
	var ce websocket.CloseError
	if !errors.As(err, &ce) {
		t.Fatalf("read after bad offer: err = %v, want a close frame", err)
	}
	if ce.Code != websocket.StatusPolicyViolation || !strings.Contains(ce.Reason, "SDP") {
		t.Errorf("close = %d %q, want %d with the SDP error", ce.Code, ce.Reason, websocket.StatusPolicyViolation)
	}
}

// A participant that publishes more than maxTracks tracks is disconnected.
func TestTooManyTracksEndsSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws := dial(t, ctx, newTestServer(t))
	write(t, ctx, ws, Message{Type: "join", Room: "r", Name: "a"})
	if m := read(t, ctx, ws); m.Type != "joined" {
		t.Fatalf("first message type = %q, want joined", m.Type)
	}

	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	var tracks []*webrtc.TrackLocalStaticRTP
	for i := range maxTracks + 1 {
		track, err := webrtc.NewTrackLocalStaticRTP(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			fmt.Sprintf("audio-%d", i), "stream",
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pc.AddTrack(track); err != nil {
			t.Fatal(err)
		}
		tracks = append(tracks, track)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-done
	write(t, ctx, ws, Message{Type: "offer", Target: targetPub, SDP: pc.LocalDescription().SDP})
	answer := read(t, ctx, ws)
	if answer.Type != "answer" {
		t.Fatalf("reply to offer type = %q, want answer", answer.Type)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer.SDP}); err != nil {
		t.Fatal(err)
	}

	// The server sees a track only after its first packet arrives.
	go func() {
		pkt := &rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 111}, Payload: []byte{0xf8, 0xff, 0xfe}}
		for ctx.Err() == nil {
			for _, track := range tracks {
				_ = track.WriteRTP(pkt)
			}
			pkt.SequenceNumber++
			pkt.Timestamp += 960
			time.Sleep(20 * time.Millisecond)
		}
	}()

	for {
		_, _, err := ws.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if !errors.As(err, &ce) {
			t.Fatalf("read: err = %v, want a close frame", err)
		}
		if !strings.Contains(ce.Reason, "at most") {
			t.Errorf("close reason = %q, want the track limit", ce.Reason)
		}
		return
	}
}

func joinRoom(t *testing.T, ctx context.Context, url, name string) (*websocket.Conn, Message) {
	t.Helper()
	ws := dial(t, ctx, url)
	write(t, ctx, ws, Message{Type: "join", Room: "r", Name: name})
	m := read(t, ctx, ws)
	if m.Type != "joined" {
		t.Fatalf("%s: first message type = %q, want joined", name, m.Type)
	}
	return ws, m
}

func readType(t *testing.T, ctx context.Context, ws *websocket.Conn, typ string) Message {
	t.Helper()
	for {
		if m := read(t, ctx, ws); m.Type == typ {
			return m
		}
	}
}

func TestChatReachesEveryoneInRoom(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, joinedA := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")

	write(t, ctx, a, Message{Type: "chat", Text: "你好"})
	for name, ws := range map[string]*websocket.Conn{"sender": a, "other": b} {
		m := readType(t, ctx, ws, "chat")
		if m.ID != joinedA.ID || m.Name != "a" || m.Text != "你好" {
			t.Errorf("%s got chat %+v, want id %s, name a, text 你好", name, m, joinedA.ID)
		}
	}
}

func TestChatFloodIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, _ := joinRoom(t, ctx, newTestServer(t), "a")
	for range chatBurst + 1 {
		write(t, ctx, a, Message{Type: "chat", Text: "x"})
	}
	// The error comes straight from the sender's actor while chat goes through the room,
	// so the two can arrive in either order.
	chats, refused := 0, 0
	for range chatBurst + 1 {
		switch m := read(t, ctx, a); {
		case m.Type == "chat":
			chats++
		case m.Type == "error" && strings.Contains(m.Error, "too fast"):
			refused++
		default:
			t.Fatalf("unexpected message %+v", m)
		}
	}
	if chats != chatBurst || refused != 1 {
		t.Errorf("after %d messages: %d relayed and %d refused, want %d and 1", chatBurst+1, chats, refused, chatBurst)
	}
}

func TestRaisedHandIsSharedAndClearedOnLeave(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, joinedA := joinRoom(t, ctx, url, "a")
	raised := true
	write(t, ctx, a, Message{Type: "hand", Hand: &raised})
	if m := readType(t, ctx, a, "hand"); m.ID != joinedA.ID || m.Hand == nil || !*m.Hand {
		t.Fatalf("raise: got %+v, want hand true for %s", m, joinedA.ID)
	}

	b, joinedB := joinRoom(t, ctx, url, "b")
	if len(joinedB.Peers) != 1 || !joinedB.Peers[0].Hand {
		t.Fatalf("late joiner peers = %+v, want a with a raised hand", joinedB.Peers)
	}

	if err := a.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	readType(t, ctx, b, "peer-left")
	_, joinedC := joinRoom(t, ctx, url, "c")
	for _, p := range joinedC.Peers {
		if p.Hand {
			t.Errorf("after a left, peer %+v still has a raised hand", p)
		}
	}
}

// What a participant turns off, on joining or later, must reach everyone already in the
// room and everyone who joins after.
func TestMicAndCameraStateIsShared(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newTestServer(t)
	off, on := true, false
	a := dial(t, ctx, url)
	write(t, ctx, a, Message{Type: "join", Room: "r", Name: "a", MicOff: &off, CameraOff: &on})
	joinedA := readType(t, ctx, a, "joined")
	if joinedA.Self == nil || !joinedA.Self.MicOff || joinedA.Self.CameraOff {
		t.Fatalf("a's own info = %+v, want mic off and camera on", joinedA.Self)
	}

	b, joinedB := joinRoom(t, ctx, url, "b")
	if len(joinedB.Peers) != 1 || !joinedB.Peers[0].MicOff || joinedB.Peers[0].CameraOff {
		t.Fatalf("b sees peers %+v, want a with mic off and camera on", joinedB.Peers)
	}

	write(t, ctx, a, Message{Type: "state", MicOff: &on, CameraOff: &off})
	m := readType(t, ctx, b, "state")
	if m.ID != joinedA.ID || m.MicOff == nil || *m.MicOff || m.CameraOff == nil || !*m.CameraOff {
		t.Fatalf("b got %+v, want a with mic on and camera off", m)
	}

	_, joinedC := joinRoom(t, ctx, url, "c")
	for _, p := range joinedC.Peers {
		if p.ID == joinedA.ID && (p.MicOff || !p.CameraOff) {
			t.Errorf("c sees a as %+v, want mic on and camera off", p)
		}
	}
}

// publishAudio offers one Opus track per ID from a new pion client, with sources as the
// offer's source map, and sends a packet on each every 20 ms until ctx ends.
func publishAudio(t *testing.T, ctx context.Context, ws *websocket.Conn, ids []string, sources map[string]string) {
	t.Helper()
	publishAudioWith(t, ctx, ws, ids, sources, webrtc.NewPeerConnection)
}

type newPC func(webrtc.Configuration) (*webrtc.PeerConnection, error)

// tcpOnly makes peer connections that gather and accept only TCP candidates, like a
// browser behind a firewall that blocks UDP.
func tcpOnly(c webrtc.Configuration) (*webrtc.PeerConnection, error) {
	se := webrtc.SettingEngine{}
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeTCP4})
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(c)
}

func publishAudioWith(t *testing.T, ctx context.Context, ws *websocket.Conn, ids []string, sources map[string]string, newPC newPC) {
	t.Helper()
	pc, err := newPC(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	var tracks []*webrtc.TrackLocalStaticRTP
	for _, id := range ids {
		track, err := webrtc.NewTrackLocalStaticRTP(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			id, "stream",
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pc.AddTrack(track); err != nil {
			t.Fatal(err)
		}
		tracks = append(tracks, track)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-done
	write(t, ctx, ws, Message{Type: "offer", Target: targetPub, SDP: pc.LocalDescription().SDP, Sources: sources})
	answer := readType(t, ctx, ws, "answer")
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer.SDP}); err != nil {
		t.Fatal(err)
	}
	go func() {
		pkt := &rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 111}, Payload: []byte{0xf8, 0xff, 0xfe}}
		for ctx.Err() == nil {
			for _, track := range tracks {
				_ = track.WriteRTP(pkt)
			}
			pkt.SequenceNumber++
			pkt.Timestamp += 960
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

// subscriber answers every subscriber offer on ws from a pion client and reports each
// remote track whose first packet has arrived, by track ID and stream ID.
func subscriber(t *testing.T, ctx context.Context, ws *websocket.Conn) <-chan [2]string {
	t.Helper()
	return subscriberWith(t, ctx, ws, webrtc.NewPeerConnection)
}

func subscriberWith(t *testing.T, ctx context.Context, ws *websocket.Conn, newPC newPC) <-chan [2]string {
	t.Helper()
	pc, err := newPC(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	got := make(chan [2]string, 8)
	pc.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, err := remote.ReadRTP(); err == nil {
			got <- [2]string{remote.ID(), remote.StreamID()}
		}
	})
	go func() {
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var m Message
			if json.Unmarshal(data, &m) != nil || m.Type != "offer" {
				continue
			}
			if pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP}) != nil {
				return
			}
			answer, err := pc.CreateAnswer(nil)
			if err != nil {
				return
			}
			done := webrtc.GatheringCompletePromise(pc)
			if pc.SetLocalDescription(answer) != nil {
				return
			}
			<-done
			data, _ = json.Marshal(Message{Type: "answer", Target: targetSub, SDP: pc.LocalDescription().SDP})
			if ws.Write(ctx, websocket.MessageText, data) != nil {
				return
			}
		}
	}()
	return got
}

func TestAudioPacketsReachSubscribers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, joinedA := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	got := subscriber(t, ctx, b)
	publishAudio(t, ctx, a, []string{"mic"}, nil)

	select {
	case track := <-got:
		if track != [2]string{"mic", joinedA.ID} {
			t.Errorf("received track %v, want mic in stream %s", track, joinedA.ID)
		}
	case <-ctx.Done():
		t.Fatal("subscriber received no audio packet within 10 s")
	}
}

func TestMediaFlowsOverTCPWhenUDPIsBlocked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, joinedA := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	got := subscriberWith(t, ctx, b, tcpOnly)
	publishAudioWith(t, ctx, a, []string{"mic"}, nil, tcpOnly)

	select {
	case track := <-got:
		if track != [2]string{"mic", joinedA.ID} {
			t.Errorf("received track %v, want mic in stream %s", track, joinedA.ID)
		}
	case <-ctx.Done():
		t.Fatal("TCP-only subscriber received no audio packet within 10 s")
	}
}

// A subscriber that leaves must stop costing the publisher's forwarding loop anything.
func TestLeavingSubscriberIsRemovedFromTracks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, err := NewServer(Config{})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	t.Cleanup(func() {
		hs.Close()
		_ = srv.Close()
	})
	url := "ws" + strings.TrimPrefix(hs.URL, "http")
	a, _ := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	got := subscriber(t, ctx, b)
	publishAudio(t, ctx, a, []string{"mic"}, nil)
	select {
	case <-got:
	case <-ctx.Done():
		t.Fatal("subscriber received no audio packet")
	}

	downs := func() int {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		n := -1
		for room := range srv.members {
			done := make(chan struct{})
			room.q.push(func() {
				defer close(done)
				for _, ts := range room.tracks {
					for _, tr := range ts {
						tr.mu.RLock()
						n = len(tr.downs)
						tr.mu.RUnlock()
					}
				}
			})
			<-done
		}
		return n
	}
	if n := downs(); n != 1 {
		t.Fatalf("down tracks before b leaves = %d, want 1", n)
	}
	if err := b.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	readType(t, ctx, a, "peer-left")
	deadline := time.Now().Add(2 * time.Second)
	for downs() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("down tracks 2 s after b left = %d, want 0", downs())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Screen tracks reach subscribers in their own stream, so clients can show them apart
// from the camera.
func TestScreenTracksUseTheirOwnStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, joinedA := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	got := subscriber(t, ctx, b)
	publishAudio(t, ctx, a, []string{"mic", "share-audio"}, map[string]string{"share-audio": sourceScreenAudio})

	want := map[[2]string]bool{
		{"mic", joinedA.ID}:                     true,
		{"share-audio", joinedA.ID + "-screen"}: true,
	}
	for len(want) > 0 {
		select {
		case track := <-got:
			if !want[track] {
				t.Fatalf("received track %v, want one of %v", track, want)
			}
			delete(want, track)
		case <-ctx.Done():
			t.Fatalf("tracks not received within 10 s: %v", want)
		}
	}
}

// newAdmitServer starts a server whose only room is "r", moderated by whoever connects
// with ?as=mod. Others join as guests, and other rooms do not exist.
func newAdmitServer(t *testing.T) string {
	t.Helper()
	srv, err := NewServer(Config{Admit: func(r *http.Request, room string) (Admission, error) {
		if room != "r" {
			return Admission{}, ErrNoRoom
		}
		if r.URL.Query().Get("as") == "mod" {
			return Admission{User: "sub-mod", Name: "Moderator", Moderator: true}, nil
		}
		return Admission{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	t.Cleanup(func() {
		hs.Close()
		_ = srv.Close()
	})
	return "ws" + strings.TrimPrefix(hs.URL, "http")
}

func closeReason(t *testing.T, ctx context.Context, ws *websocket.Conn) string {
	t.Helper()
	for {
		_, _, err := ws.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if !errors.As(err, &ce) {
			t.Fatalf("read: err = %v, want a close frame", err)
		}
		return ce.Reason
	}
}

func TestJoiningAMissingRoomFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws := dial(t, ctx, newAdmitServer(t))
	write(t, ctx, ws, Message{Type: "join", Room: "other", Name: "a"})
	if reason := closeReason(t, ctx, ws); !strings.Contains(reason, "does not exist") {
		t.Errorf("close reason = %q, want that the room does not exist", reason)
	}
}

func TestSignedInNameAndRolesAreShown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newAdmitServer(t)
	_, joinedMod := joinRoom(t, ctx, url+"?as=mod", "chosen name")
	if s := joinedMod.Self; s == nil || s.Name != "Moderator" || !s.Verified || !s.Moderator {
		t.Fatalf("moderator's own info = %+v, want the ID name, verified, moderator", s)
	}
	_, joinedGuest := joinRoom(t, ctx, url, "guest")
	if s := joinedGuest.Self; s == nil || s.Verified || s.Moderator {
		t.Errorf("guest's own info = %+v, want neither verified nor moderator", s)
	}
	if len(joinedGuest.Peers) != 1 || !joinedGuest.Peers[0].Moderator || joinedGuest.Peers[0].Name != "Moderator" {
		t.Errorf("guest sees peers %+v, want the verified moderator", joinedGuest.Peers)
	}
}

func TestGuestCannotModerate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newAdmitServer(t)
	_, joinedMod := joinRoom(t, ctx, url+"?as=mod", "m")
	guest, _ := joinRoom(t, ctx, url, "g")
	for _, m := range []Message{{Type: "remove", ID: joinedMod.ID}, {Type: "mute", ID: joinedMod.ID}, {Type: "end"}, {Type: "stop-share"}} {
		write(t, ctx, guest, m)
		if got := readType(t, ctx, guest, "error"); !strings.Contains(got.Error, "moderator") {
			t.Errorf("guest %s: error = %q, want that only the moderator can", m.Type, got.Error)
		}
	}
}

func TestModeratorMutesAndRemoves(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newAdmitServer(t)
	mod, _ := joinRoom(t, ctx, url+"?as=mod", "m")
	guest, joinedGuest := joinRoom(t, ctx, url, "g")

	write(t, ctx, mod, Message{Type: "mute", ID: joinedGuest.ID})
	if m := readType(t, ctx, guest, "mute"); m.Name != "Moderator" {
		t.Errorf("mute message = %+v, want it to name the moderator", m)
	}
	write(t, ctx, mod, Message{Type: "remove", ID: joinedGuest.ID})
	if reason := closeReason(t, ctx, guest); reason != reasonRemoved {
		t.Errorf("removed guest's close reason = %q, want %q", reason, reasonRemoved)
	}
	if m := readType(t, ctx, mod, "peer-left"); m.ID != joinedGuest.ID {
		t.Errorf("peer-left for %q, want the removed guest %q", m.ID, joinedGuest.ID)
	}
}

func TestModeratorEndsMeetingForEveryone(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newAdmitServer(t)
	mod, _ := joinRoom(t, ctx, url+"?as=mod", "m")
	a, _ := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	write(t, ctx, mod, Message{Type: "end"})
	for name, ws := range map[string]*websocket.Conn{"moderator": mod, "a": a, "b": b} {
		if reason := closeReason(t, ctx, ws); reason != reasonEnded {
			t.Errorf("%s close reason = %q, want %q", name, reason, reasonEnded)
		}
	}
}

// A page on another site must not open a session that carries the visitor's cookie.
func TestCrossSiteWebSocketIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newTestServer(t)
	_, res, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}})
	if err == nil {
		t.Fatal("dial from another origin succeeded, want it refused")
	}
	if res == nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("dial from another origin: response %v, want 403", res)
	}
}

// fakeSink counts the packets a recorded track receives.
type fakeSink struct {
	info    TrackInfo
	packets atomic.Int64
	closed  atomic.Bool
}

func (s *fakeSink) Write(uint16, uint32, []byte) { s.packets.Add(1) }
func (s *fakeSink) Close() error                 { s.closed.Store(true); return nil }

func newRecordingServer(t *testing.T, recording bool) (string, chan *fakeSink) {
	t.Helper()
	sinks := make(chan *fakeSink, 8)
	srv, err := NewServer(Config{
		Admit: func(*http.Request, string) (Admission, error) { return Admission{Recording: recording}, nil },
		Record: func(info TrackInfo) (Sink, error) {
			s := &fakeSink{info: info}
			sinks <- s
			return s, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	t.Cleanup(func() {
		hs.Close()
		_ = srv.Close()
	})
	return "ws" + strings.TrimPrefix(hs.URL, "http"), sinks
}

func TestRecordingRoomRecordsEachAudioTrack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url, sinks := newRecordingServer(t, true)
	a, joined := joinRoom(t, ctx, url, "a")
	if !joined.Recording {
		t.Error("joined message does not say the room is recording")
	}
	publishAudio(t, ctx, a, []string{"mic"}, nil)
	var s *fakeSink
	select {
	case s = <-sinks:
	case <-ctx.Done():
		t.Fatal("no recording started for the microphone")
	}
	if s.info.Room != "r" || s.info.Track != "mic" || s.info.Source != sourceMicrophone || s.info.Name != "a" || s.info.Meeting == "" {
		t.Errorf("recorded track info = %+v, want room r, track mic, microphone, name a, and a meeting ID", s.info)
	}
	for s.packets.Load() < 10 {
		if ctx.Err() != nil {
			t.Fatalf("recording got %d packets, want at least 10", s.packets.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := a.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	for !s.closed.Load() {
		if ctx.Err() != nil {
			t.Fatal("recording was not closed after the publisher left")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRoomWithoutRecordingRecordsNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url, sinks := newRecordingServer(t, false)
	a, joined := joinRoom(t, ctx, url, "a")
	if joined.Recording {
		t.Error("joined message says recording in a room that does not record")
	}
	b, _ := joinRoom(t, ctx, url, "b")
	got := subscriber(t, ctx, b)
	publishAudio(t, ctx, a, []string{"mic"}, nil)
	<-got
	select {
	case s := <-sinks:
		t.Errorf("recording started for %+v in a room that does not record", s.info)
	default:
	}
}

func joinWith(t *testing.T, ctx context.Context, url string, m Message) (*websocket.Conn, Message) {
	t.Helper()
	ws := dial(t, ctx, url)
	write(t, ctx, ws, m)
	return ws, readType(t, ctx, ws, "joined")
}

func TestReconnectReplacesTheOldSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	old, joinedOld := joinRoom(t, ctx, url, "a")
	if joinedOld.Resume == "" {
		t.Fatal("joined message has no resume secret")
	}
	b, _ := joinRoom(t, ctx, url, "b")

	_, joinedNew := joinWith(t, ctx, url, Message{Type: "join", Room: "r", Name: "a", Resume: joinedOld.Resume})
	if len(joinedNew.Peers) != 1 || joinedNew.Peers[0].Name != "b" {
		t.Errorf("reconnected client sees peers %+v, want only b", joinedNew.Peers)
	}
	if joinedNew.Resume == "" || joinedNew.Resume == joinedOld.Resume {
		t.Errorf("reconnected client got resume %q, want a new secret", joinedNew.Resume)
	}
	if left := readType(t, ctx, b, "peer-left"); left.ID != joinedOld.ID {
		t.Errorf("b saw %s leave, want the old session %s", left.ID, joinedOld.ID)
	}
	if joined := readType(t, ctx, b, "peer-joined"); joined.ID != joinedNew.ID {
		t.Errorf("b saw %s join, want the new session %s", joined.ID, joinedNew.ID)
	}
	if reason := closeReason(t, ctx, old); reason != reasonReplaced {
		t.Errorf("old session close reason = %q, want %q", reason, reasonReplaced)
	}
}

func TestWrongResumeSecretReplacesNobody(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := newTestServer(t)
	joinRoom(t, ctx, url, "a")
	_, joined := joinWith(t, ctx, url, Message{Type: "join", Room: "r", Name: "x", Resume: "not-a-secret"})
	if len(joined.Peers) != 1 || joined.Peers[0].Name != "a" {
		t.Errorf("peers = %+v, want a still in the room", joined.Peers)
	}
}

func TestUnresponsiveClientLeavesTheRoom(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServerWith(t, func(s *Server) {
		s.pingInterval = 100 * time.Millisecond
		s.pingTimeout = 200 * time.Millisecond
	})
	// A client answers pings only while it reads, so one that stops reading looks like
	// a lost connection.
	_, joinedGone := joinRoom(t, ctx, url, "gone")
	b, _ := joinRoom(t, ctx, url, "b")
	// b must keep reading for its own pings to be answered.
	if left := readType(t, ctx, b, "peer-left"); left.ID != joinedGone.ID {
		t.Errorf("b saw %s leave, want %s", left.ID, joinedGone.ID)
	}
}

// syncBuffer collects log output written from several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A participant who leaves must be logged once with how they connected and how much
// media went each way, so a bad meeting can be explained afterwards.
func TestLeavingParticipantIsLoggedWithTraffic(t *testing.T) {
	logs := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, _ := joinRoom(t, ctx, url, "a")
	b, joinedB := joinRoom(t, ctx, url, "b")
	got := subscriber(t, ctx, b)
	publishAudio(t, ctx, a, []string{"mic"}, nil)
	select {
	case <-got:
	case <-ctx.Done():
		t.Fatal("subscriber received no audio within 10 s")
	}
	time.Sleep(1200 * time.Millisecond)
	if err := b.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`msg="participant left" room=r peer=` + joinedB.ID + ` guest=true seconds=\d+ transport=udp rtt_ms=-?\d+ in_kbps=0 out_kbps=(\d*[1-9][\d.]*|\d+\.\d*[1-9]\d*) `)
	for ctx.Err() == nil {
		if pattern.MatchString(logs.String()) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no leave line matching %s in:\n%s", pattern, logs)
}

// A second screen share is refused, so the room never sends two screen streams, and the
// person refused stays in the meeting.
func TestOnlyOneScreenIsSharedAtATime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, _ := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	publishAudio(t, ctx, a, []string{"share-audio"}, map[string]string{"share-audio": sourceScreenAudio})

	write(t, ctx, b, Message{Type: "offer", Target: targetPub, SDP: "v=0", Sources: map[string]string{"s": sourceScreen}})
	if m := readType(t, ctx, b, "share-denied"); m.Name != "a" {
		t.Errorf("share-denied names %q, want the sharer a", m.Name)
	}
	write(t, ctx, b, Message{Type: "chat", Text: "still here"})
	readType(t, ctx, b, "chat")
}

func TestLeavingGivesUpTheScreenShare(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newTestServer(t)
	a, _ := joinRoom(t, ctx, url, "a")
	b, _ := joinRoom(t, ctx, url, "b")
	sources := map[string]string{"share-audio": sourceScreenAudio}
	publishAudio(t, ctx, a, []string{"share-audio"}, sources)
	_ = a.Close(websocket.StatusNormalClosure, "")
	readType(t, ctx, b, "peer-left")
	// Fails if the share is still held: the answer never comes.
	publishAudio(t, ctx, b, []string{"share-audio"}, sources)
}

func TestModeratorStopsTheScreenShare(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := newAdmitServer(t)
	mod, _ := joinRoom(t, ctx, url+"?as=mod", "m")
	guest, _ := joinRoom(t, ctx, url, "g")
	publishAudio(t, ctx, guest, []string{"share-audio"}, map[string]string{"share-audio": sourceScreenAudio})
	write(t, ctx, mod, Message{Type: "stop-share"})
	if m := readType(t, ctx, guest, "stop-share"); m.Name != "Moderator" {
		t.Errorf("stop-share = %+v, want it to name the moderator", m)
	}
}

func TestSetScreenAllowsOneHolder(t *testing.T) {
	r := &Room{}
	a, b := &participant{name: "a"}, &participant{name: "b"}
	if _, ok := r.setScreen(a, true); !ok {
		t.Fatal("first share refused")
	}
	if _, ok := r.setScreen(a, true); !ok {
		t.Error("holder refused when it offers again")
	}
	if holder, ok := r.setScreen(b, true); ok || holder != "a" {
		t.Errorf("second share = (%q, %v), want (a, false)", holder, ok)
	}
	r.setScreen(b, false)
	if _, ok := r.setScreen(b, true); ok {
		t.Error("a non-holder giving up took the share from the holder")
	}
	r.setScreen(a, false)
	if _, ok := r.setScreen(b, true); !ok {
		t.Error("share still held after its holder gave it up")
	}
}

func TestSharesScreen(t *testing.T) {
	for _, tt := range []struct {
		sources map[string]string
		want    bool
	}{
		{nil, false},
		{map[string]string{"a": sourceCamera, "b": sourceMicrophone}, false},
		{map[string]string{"a": sourceCamera, "b": sourceScreen}, true},
		{map[string]string{"a": sourceScreenAudio}, true},
	} {
		if got := sharesScreen(tt.sources); got != tt.want {
			t.Errorf("sharesScreen(%v) = %v, want %v", tt.sources, got, tt.want)
		}
	}
}
