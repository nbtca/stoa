package main

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// Drop a packet after Pion has cached it, so only a retransmission can deliver it.
type dropOnce struct {
	net.PacketConn
	ssrc    uint32
	seq     uint16
	dropped bool
}

func (c *dropOnce) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := c.PacketConn.ReadFrom(b)
	if !c.dropped && err == nil && n >= 12 && b[0]>>6 == 2 &&
		binary.BigEndian.Uint32(b[8:12]) == c.ssrc && binary.BigEndian.Uint16(b[2:4]) == c.seq {
		c.dropped = true
		return c.PacketConn.ReadFrom(b)
	}
	return n, addr, err
}

func TestSecondEncodingAnswersNACK(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func(c io.Closer) {
		t.Cleanup(func() { check(c.Close()) })
	}
	pub, err := publish("test", "l", "h")
	check(err)
	cleanup(pub.pc)
	udp, err := net.ListenPacket("udp4", ":0")
	check(err)
	const seq = 50
	target := pub.sender.GetParameters().Encodings[1].SSRC
	mux := webrtc.NewICEUDPMux(nil, &dropOnce{PacketConn: udp, ssrc: uint32(target), seq: seq})
	cleanup(mux)
	settings := udp4Only()
	settings.SetICEUDPMux(mux)
	sub, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	check(err)
	cleanup(sub)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	sub.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				return
			}
			if track.SSRC() == target && pkt.SequenceNumber == seq {
				cancel()
				return
			}
		}
	})
	offer, err := pub.offer()
	check(err)
	check(sub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}))
	answer, err := sub.CreateAnswer(nil)
	check(err)
	gathered := webrtc.GatheringCompletePromise(sub)
	check(sub.SetLocalDescription(answer))
	<-gathered
	check(pub.pc.SetRemoteDescription(*sub.LocalDescription()))
	check(pub.run(ctx, "test", nil))
	if ctx.Err() != context.Canceled {
		t.Fatal("the high encoding never recovered the dropped packet")
	}
}

func TestGaleneCandidateBeforeOffer(t *testing.T) {
	s := &galeneSession{pending: make(map[string][]webrtc.ICECandidateInit)}
	candidate := webrtc.ICECandidateInit{Candidate: "candidate:1 1 UDP 1 127.0.0.1 12345 typ host"}
	if err := s.handle(galeneMessage{Type: "ice", Id: "cam", Candidate: &candidate}); err != nil {
		t.Fatal(err)
	}
	if got := s.pending["cam"]; len(got) != 1 || got[0].Candidate != candidate.Candidate {
		t.Fatalf("queued candidates = %v, want the early candidate", got)
	}
	if err := s.handle(galeneMessage{Type: "close", Id: "cam"}); err != nil {
		t.Fatal(err)
	}
	if len(s.pending) != 0 {
		t.Fatal("closing an unoffered connection left a stale candidate")
	}
}
