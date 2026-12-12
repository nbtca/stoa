package sfu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func newTestServer(t *testing.T) string {
	t.Helper()
	srv, err := NewServer(Config{})
	if err != nil {
		t.Fatal(err)
	}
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
	for range chatBurst {
		if m := read(t, ctx, a); m.Type != "chat" {
			t.Fatalf("message within the burst: type = %q, want chat", m.Type)
		}
	}
	if m := read(t, ctx, a); m.Type != "error" || !strings.Contains(m.Error, "too fast") {
		t.Errorf("message over the burst: got %+v, want a too-fast error", m)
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
