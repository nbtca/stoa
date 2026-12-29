// Package sfu forwards each participant's audio and video to everyone else in the same room.
package sfu

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/webrtc/v4"
)

const opusPayloadType = 111

// Config holds the network settings for media transport.
type Config struct {
	// ICEPort is the UDP port that carries all media, and the TCP port for clients that
	// cannot reach it over UDP. Zero picks a free port for each.
	ICEPort int
	// PublicIPs replace the host's own addresses in ICE candidates when the server sits behind 1:1 NAT.
	PublicIPs []string
	// Admit decides who may join a room. Nil admits everyone to every room as a guest.
	Admit func(r *http.Request, room string) (Admission, error)
	// Record starts recording one audio track of a meeting in a room whose Admission set
	// Recording. Nil records nothing.
	Record func(TrackInfo) (Sink, error)
}

// TrackInfo describes a published audio track to the recorder.
type TrackInfo struct {
	Room string
	// Meeting identifies one meeting in the room: it starts when the first person joins
	// and ends when the last one leaves. It is safe to use as a file name.
	Meeting string
	Track   string
	Source  string
	// User is the m1ngsama ID subject of the publisher, empty for a guest.
	User string
	Name string
}

// Sink receives the RTP packets of one recorded track. Write must not block, and must
// copy payload if it keeps it. Close is called once, after the last Write.
type Sink interface {
	Write(seq uint16, ts uint32, payload []byte)
	Close() error
}

// Admission is what a participant may do in the room it joins.
type Admission struct {
	// User is the m1ngsama ID subject of a signed-in participant, empty for a guest.
	User string
	// Name replaces the name the client asked for when the participant is signed in.
	Name string
	// Moderator lets the participant mute and remove others and end the meeting.
	Moderator bool
	// Recording is whether the room records its meetings. It takes effect when a meeting
	// starts, so changing it mid-meeting applies from the next one.
	Recording bool
}

// ErrNoRoom is what Admit returns for a room that was never created.
var ErrNoRoom = errors.New("no such room")

// Server accepts WebSocket signalling connections and owns the rooms.
type Server struct {
	// pubAPI adds TWCC feedback for publishers; subAPI has none, because down tracks
	// do not write the transport-cc header extension.
	pubAPI  *webrtc.API
	subAPI  *webrtc.API
	udp     net.PacketConn
	udpMux  ice.UDPMux
	tcp     net.Listener
	tcpMux  ice.TCPMux
	mu      sync.Mutex
	rooms   map[string]*Room
	members map[*Room]int
	admit   func(r *http.Request, room string) (Admission, error)
	record  func(TrackInfo) (Sink, error)
	// pingInterval and pingTimeout are fixed before the server handles a request.
	pingInterval time.Duration
	pingTimeout  time.Duration
	done         chan struct{}
}

// NewServer listens on cfg.ICEPort and returns a server ready to accept connections.
func NewServer(cfg Config) (*Server, error) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.ICEPort})
	if err != nil {
		return nil, fmt.Errorf("listen on UDP port %d: %w", cfg.ICEPort, err)
	}
	tcp, err := net.ListenTCP("tcp", &net.TCPAddr{Port: cfg.ICEPort})
	if err != nil {
		_ = udp.Close()
		return nil, fmt.Errorf("listen on TCP port %d: %w", cfg.ICEPort, err)
	}
	udpMux := webrtc.NewICEUDPMux(nil, mediaConn(udp))
	tcpMux := ice.NewTCPMuxDefault(ice.TCPMuxParams{
		Listener:       tcp,
		ReadBufferSize: tcpReadBuffer,
		// A slow TCP client then loses packets, which NACK and keyframes repair, instead
		// of stalling the forwarding loop shared with every other subscriber.
		WriteBufferSize: tcpWriteBuffer,
	})
	closeMuxes := func() {
		_ = udpMux.Close()
		_ = tcpMux.Close()
	}
	pubAPI, err := newAPI(cfg, udpMux, tcpMux, true)
	if err != nil {
		closeMuxes()
		return nil, err
	}
	subAPI, err := newAPI(cfg, udpMux, tcpMux, false)
	if err != nil {
		closeMuxes()
		return nil, err
	}
	s := &Server{
		pubAPI:       pubAPI,
		subAPI:       subAPI,
		udp:          udp,
		udpMux:       udpMux,
		tcp:          tcp,
		tcpMux:       tcpMux,
		rooms:        make(map[string]*Room),
		members:      make(map[*Room]int),
		admit:        cfg.Admit,
		record:       cfg.Record,
		pingInterval: pingInterval,
		pingTimeout:  pingTimeout,
		done:         make(chan struct{}),
	}
	go s.logLoad(s.done)
	return s, nil
}

// Buffer sizes per ICE-TCP connection: 20 packets in, and about a second of 1.2 Mbit/s
// video plus audio out.
const (
	tcpReadBuffer  = 20
	tcpWriteBuffer = 256 << 10
)

// ICEAddr returns the local address of the media UDP socket.
func (s *Server) ICEAddr() net.Addr { return s.udp.LocalAddr() }

// ICETCPAddr returns the local address of the media TCP listener.
func (s *Server) ICETCPAddr() net.Addr { return s.tcp.Addr() }

// Close stops media transport. Open peer connections fail afterwards.
func (s *Server) Close() error {
	close(s.done)
	return errors.Join(s.udpMux.Close(), s.tcpMux.Close())
}

// RegisterCodecs configures the Opus and VP8 payloads used by the SFU
// and its load generator. Retransmissions use the original SSRC.
func RegisterCodecs(m *webrtc.MediaEngine) error {
	codecs := []struct {
		params webrtc.RTPCodecParameters
		kind   webrtc.RTPCodecType
	}{
		{webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2,
				SDPFmtpLine: "minptime=10;useinbandfec=1",
			},
			PayloadType: opusPayloadType,
		}, webrtc.RTPCodecTypeAudio},
		{webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
			PayloadType:        96,
		}, webrtc.RTPCodecTypeVideo},
	}
	for _, c := range codecs {
		if err := m.RegisterCodec(c.params, c.kind); err != nil {
			return fmt.Errorf("register codec %s: %w", c.params.MimeType, err)
		}
	}

	return nil
}

func newAPI(cfg Config, udpMux ice.UDPMux, tcpMux ice.TCPMux, twcc bool) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := RegisterCodecs(m); err != nil {
		return nil, err
	}
	if err := webrtc.ConfigureSimulcastExtensionHeaders(m); err != nil {
		return nil, fmt.Errorf("configure simulcast header extensions: %w", err)
	}

	ir := &interceptor.Registry{}
	// The generator asks publishers to resend lost packets. Subscribers' NACKs are answered
	// by downTrack.resend from one buffer per received encoding: pion's responder keeps a
	// 1460-byte copy of each packet per subscriber, most of the server's memory.
	m.RegisterFeedback(webrtc.RTCPFeedback{Type: "nack"}, webrtc.RTPCodecTypeVideo)
	m.RegisterFeedback(webrtc.RTCPFeedback{Type: "nack", Parameter: "pli"}, webrtc.RTPCodecTypeVideo)
	generator, err := nack.NewGeneratorInterceptor()
	if err != nil {
		return nil, fmt.Errorf("configure NACK: %w", err)
	}
	ir.Add(generator)
	if err := webrtc.ConfigureRTCPReports(ir); err != nil {
		return nil, fmt.Errorf("configure RTCP reports: %w", err)
	}
	// Transport-wide congestion control feedback lets a publishing browser estimate its
	// uplink. Without it the browser falls back to a slow loss-based estimate and takes
	// several seconds to start its high simulcast encoding.
	if twcc {
		if err := webrtc.ConfigureTWCCSender(m, ir); err != nil {
			return nil, fmt.Errorf("configure TWCC: %w", err)
		}
	} else {
		m.RegisterFeedback(webrtc.RTCPFeedback{Type: webrtc.TypeRTCPFBGoogREMB}, webrtc.RTPCodecTypeVideo)
	}

	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(udpMux)
	se.SetICETCPMux(tcpMux)
	se.SetNetworkTypes([]webrtc.NetworkType{
		webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6, webrtc.NetworkTypeTCP4, webrtc.NetworkTypeTCP6,
	})
	if len(cfg.PublicIPs) > 0 {
		err := se.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{
			External:        cfg.PublicIPs,
			AsCandidateType: webrtc.ICECandidateTypeHost,
			Mode:            webrtc.ICEAddressRewriteReplace,
		})
		if err != nil {
			return nil, fmt.Errorf("set public IPs: %w", err)
		}
	}

	return webrtc.NewAPI(
		webrtc.WithMediaEngine(m),
		webrtc.WithInterceptorRegistry(ir),
		webrtc.WithSettingEngine(se),
	), nil
}

// ServeHTTP upgrades the request to a WebSocket and runs one participant until it disconnects.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Accept refuses an Origin whose host differs from the request's, so other sites
	// cannot join rooms with a visitor's session cookie.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		slog.Info("websocket upgrade failed", "remote", r.RemoteAddr, "err", err)
		return
	}
	conn.SetReadLimit(1 << 20)
	admit := func(room string) (Admission, error) {
		if s.admit == nil {
			return Admission{}, nil
		}
		return s.admit(r, room)
	}
	serveParticipant(r.Context(), s, conn, admit)
}

func (s *Server) acquire(name string, recording bool) *Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[name]
	if !ok {
		r = newRoom(name, recording)
		s.rooms[name] = r
	}
	s.members[r]++
	return r
}

func (s *Server) release(r *Room) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members[r]--
	if s.members[r] == 0 {
		delete(s.members, r)
		delete(s.rooms, r.name)
		r.stop()
	}
}
