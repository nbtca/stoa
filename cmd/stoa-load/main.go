// Command stoa-load measures what the SFU costs. With -serve it runs a bare SFU that
// admits everyone, so its CPU and memory can be read from its own process. Otherwise it
// joins -peers synthetic participants to -room: each publishes VP8 in two simulcast
// encodings at the web client's bitrates plus Opus, and subscribes to everyone else at
// -layer. It reports what the participants received. With -screen, load-0 also shares a
// screen like the web client does, one encoding at 3 Mbit/s, and the report adds what each
// viewer received of it.
//
// With -galene the participants speak Galene's protocol instead, to the group named by -room
// that lets anyone present with the password load. Run Galene with -insecure.
//
// Run both sides on Linux. On macOS loopback, more than about ten participants at the
// high layer lose packets and DTLS handshakes before they reach the SFU.
// Use sample.sh on each host during the measurement to record CPU, RSS, interface
// traffic and UDP buffer errors. Subscriber counts cover only RTP that arrived.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"github.com/nbtca/stoa/internal/sfu"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "stoa-load:", err)
		os.Exit(1)
	}
}

type meeting struct {
	room, layer string
	visible     int
	onDemand    bool
}

func run() error {
	serve := flag.Bool("serve", false, "run a bare SFU instead of participants")
	httpAddr := flag.String("http", "127.0.0.1:18180", "signalling `address` to serve on, or to connect to")
	icePort := flag.Int("ice-port", 17981, "media `port` of the SFU, with -serve")
	peers := flag.Int("peers", 10, "`number` of participants")
	room := flag.String("room", "load", "room or Galene group to join")
	layer := flag.String("layer", "low", "camera layers to receive: low, high or pinned (first visible camera high, others low)")
	visible := flag.Int("visible", 0, "`number` of other participants' video each one receives, as on a grid page; 0 for all")
	duration := flag.Duration("duration", 30*time.Second, "how long to measure after everyone receives everyone")
	galene := flag.Bool("galene", false, "speak Galene's protocol instead of Stoa's")
	onDemand := flag.Bool("on-demand", false, "pause unused camera encodings when Stoa requests it")
	screen := flag.Bool("screen", false, "let load-0 share a 3 Mbit/s screen that everyone else watches")
	flag.Parse()
	if *onDemand && (*galene || *serve) {
		return errors.New("-on-demand requires a Stoa load client")
	}
	if *screen && (*galene || *peers < 2) {
		return errors.New("-screen needs Stoa's protocol and at least 2 -peers")
	}
	if *serve {
		return runServer(*httpAddr, *icePort)
	}
	if *peers < 1 || *duration <= 0 || *visible < 0 || *room == "" {
		return errors.New("use positive -peers and -duration, nonnegative -visible and a nonempty -room")
	}
	if *layer != "low" && *layer != "high" && *layer != "pinned" {
		return fmt.Errorf("-layer is %q, want low, high or pinned", *layer)
	}
	view := meeting{room: *room, layer: *layer, visible: *visible, onDemand: *onDemand}
	url := "ws://" + *httpAddr + "/ws"
	join := func(ctx context.Context, name string, c *counters) error {
		return participant(ctx, url, name, view, *screen && name == "load-0", c)
	}
	if *galene {
		join = func(ctx context.Context, name string, c *counters) error {
			return galeneParticipant(ctx, url, name, view, c)
		}
	}
	return runPeers(join, *peers, view, *screen, *duration)
}

func runServer(addr string, icePort int) error {
	srv, err := sfu.NewServer(sfu.Config{ICEPort: icePort})
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	mux.Handle("GET /ws", srv)
	// Profiles of the server under load, read with go tool pprof.
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/memstats", func(w http.ResponseWriter, _ *http.Request) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		_, _ = fmt.Fprintf(w, "heap in use %d MB, heap idle %d MB, released %d MB, stacks %d MB, sys %d MB, goroutines %d\n",
			m.HeapInuse>>20, m.HeapIdle>>20, m.HeapReleased>>20, m.StackInuse>>20, m.Sys>>20, runtime.NumGoroutine())
	})
	hs := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	slog.Info("bare SFU started", "http", addr, "pid", os.Getpid())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		return hs.Close()
	}
}

// Rates match the web client's camera encodings and Opus at about 32 kbit/s.
const (
	fps         = 30
	lowBitrate  = 150_000
	highBitrate = 1_200_000
	keyframeGap = 2 * time.Second
	audioBytes  = 80
	maxPayload  = 1100
)

// screenBitrate is the web client's screen encoding.
const screenBitrate = 3_000_000

type counters struct {
	upload                                             cameraUpload
	videoBytes, videoPackets, audioBytes, audioPackets atomic.Int64
	tracks                                             atomic.Int64
	// screenBytes, screenPackets and screenLost count the shared screen's video, which
	// only the viewers receive.
	screenBytes, screenPackets, screenLost atomic.Int64

	mu            sync.Mutex
	cameras       int
	perTrack      map[string]*videoTrack
	microphones   map[string]*atomic.Int64
	requestFailed atomic.Bool
}

type videoTrack struct {
	bytes                 atomic.Int64
	hidden, first, screen bool
}

func (v *videoTrack) layer(mode string) int {
	if v.hidden {
		return -1
	}
	if !v.screen && (mode == "high" || (mode == "pinned" && v.first)) {
		return 1
	}
	return 0
}

// Galene can replace a camera track when its low encoding arrives. Keep
// the publisher's place on the page and count its bytes across both tracks.
func (c *counters) video(id string, screen bool, visible int) *videoTrack {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v := c.perTrack[id]; v != nil {
		return v
	}
	if !screen {
		c.cameras++
	}
	v := &videoTrack{
		screen: screen,
		hidden: !screen && visible > 0 && c.cameras > visible,
		first:  !screen && c.cameras == 1,
	}
	c.perTrack[id] = v
	c.tracks.Add(1)
	return v
}

// Sequence gaps reveal loss only when another packet arrives. Sample each
// counter once a second to catch tracks that stop sending altogether.
type trackWatch map[*atomic.Int64]int64

func watchVideos(stats []*counters) trackWatch {
	watch := make(trackWatch)
	for _, s := range stats {
		s.mu.Lock()
		for _, v := range s.perTrack {
			if !v.hidden {
				watch[&v.bytes] = v.bytes.Load()
			}
		}
		s.mu.Unlock()
	}
	return watch
}

func (w trackWatch) sample() int {
	before := len(w)
	for v, last := range w {
		if now := v.Load(); now == last {
			delete(w, v)
		} else {
			w[v] = now
		}
	}
	return before - len(w)
}

func runPeers(join func(context.Context, string, *counters) error, n int, view meeting, screen bool, duration time.Duration) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stats := make([]*counters, n)
	errc := make(chan error, n)
	for i := range n {
		stats[i] = &counters{perTrack: map[string]*videoTrack{}}
		go func() { errc <- join(ctx, fmt.Sprintf("load-%d", i), stats[i]) }()
	}

	// Each participant receives a video and an audio track from every other one.
	want := int64(2 * (n - 1))
	deadline := time.After(60 * time.Second)
	for ready := false; !ready; {
		select {
		case err := <-errc:
			return err
		case <-deadline:
			return fmt.Errorf("not every participant received %d tracks within 60 s", want)
		case <-time.After(200 * time.Millisecond):
		}
		ready = true
		for i, s := range stats {
			need := want
			if screen && i > 0 {
				// The viewers also receive load-0's screen.
				need++
			}
			ready = ready && s.tracks.Load() >= need
		}
	}
	// Let layer switches and keyframes settle before measuring.
	time.Sleep(3 * time.Second)
	sent0, video0, audio0 := sentPackets.Load(), videoLost.Load(), audioLost.Load()
	start := snapshot(stats)
	screenStart := screenSnapshot(stats)
	trackStart := make(map[*videoTrack]int64)
	for _, s := range stats {
		s.mu.Lock()
		for _, v := range s.perTrack {
			trackStart[v] = v.bytes.Load()
		}
		s.mu.Unlock()
	}
	watch := watchVideos(stats)
	visible := len(watch)
	stalled := 0
	mics := watchAudio(stats)
	micCount, silent := len(mics), 0
	written0, errors0 := audioSent.Load(), audioWriteErrors.Load()
	if view.onDemand {
		for i, c := range stats {
			if !c.upload.told.Load() {
				return fmt.Errorf("load-%d received no camera layer instructions", i)
			}
		}
		takeCameraPublishers(stats)
	}
	audioDelay.take()
	began := time.Now()
	fmt.Fprintf(os.Stderr, "all %d participants receive everyone; measuring for %s\n", n, duration)
	for left := duration; left > 0; left -= time.Second {
		select {
		case err := <-errc:
			return err
		case <-time.After(min(left, time.Second)):
			if left >= time.Second {
				stalled += watch.sample()
				silent += mics.sample()
			}
		}
	}
	delays := audioDelay.take()
	written, failed := audioSent.Load()-written0, audioWriteErrors.Load()-errors0
	end := snapshot(stats)
	sent := sentPackets.Load() - sent0
	video, audio := videoLost.Load()-video0, audioLost.Load()-audio0
	secs := time.Since(began).Seconds()
	if view.onDemand {
		active := takeCameraPublishers(stats)
		fmt.Printf("camera publishers during measurement: low %d, high %d of %d\n", active[0], active[1], n)
	}
	var rates []int
	stats[0].mu.Lock()
	for _, v := range stats[0].perTrack {
		rates = append(rates, int(float64(v.bytes.Load()-trackStart[v])*8/secs/1000))
	}
	stats[0].mu.Unlock()
	slices.Sort(rates)
	fmt.Printf("video kbit/s that load-0 receives from each publisher: %v\n", rates)

	for i, group := range cameraRates(trackStart, view.layer, secs) {
		if len(group) != 0 {
			fmt.Printf("camera kbit/s requested %s: %d tracks, min %d, max %d\n",
				[]string{"paused", "low", "high"}[i], len(group), slices.Min(group), slices.Max(group))
		}
	}

	var total [4]int64
	for i := range n {
		if stats[i].requestFailed.Load() {
			return fmt.Errorf("load-%d could not request its camera layers", i)
		}
		for k := range total {
			total[k] += end[i][k] - start[i][k]
		}
	}
	perPeer := func(v int64) float64 { return float64(v) / secs / float64(n) }
	fmt.Printf("peers %d, layer %s, %.0f s\n", n, view.layer, secs)
	fmt.Printf("received per participant: video %.0f kbit/s (%.0f packets/s), audio %.0f kbit/s (%.0f packets/s)\n",
		perPeer(total[0])*8/1000, perPeer(total[1]), perPeer(total[2])*8/1000, perPeer(total[3]))
	packets := float64(total[1]+total[3]) / secs
	bytes := float64(total[0]+total[2]) / secs
	fmt.Printf("publishers wrote %.0f video packets/s\n", float64(sent)/secs)
	fmt.Printf("publishers wrote %d audio packets (%.2f/s per participant), %d write errors\n", written, perPeer(written), failed)
	fmt.Printf("audio delivery delay: p50 %s, p95 %s, p99 %s\n", delays.percentile(50), delays.percentile(95), delays.percentile(99))
	fmt.Printf("net change in missing video packets: %d (%.2f/s)\n", video, float64(video)/secs)
	fmt.Printf("net change in missing audio packets: %d (%.2f/s)\n", audio, float64(audio)/secs)
	if duration >= time.Second {
		fmt.Printf("visible video tracks with a full second of no packets: %d of %d\n", stalled, visible)
		fmt.Printf("audio tracks with a full second of no packets: %d of %d\n", silent, micCount)
	}
	fmt.Printf("total RTP received by subscribers: %.1f Mbit/s, %.0f packets/s\n", bytes*8/1e6, packets)
	if screen {
		reportScreen(stats, screenStart, secs)
	}
	return nil
}

func cameraRates(start map[*videoTrack]int64, layer string, secs float64) [3][]int {
	var groups [3][]int
	for v, before := range start {
		if !v.screen {
			i := v.layer(layer) + 1
			groups[i] = append(groups[i], int(float64(v.bytes.Load()-before)*8/secs/1000))
		}
	}
	return groups
}

func snapshot(stats []*counters) [][4]int64 {
	out := make([][4]int64, len(stats))
	for i, s := range stats {
		out[i] = [4]int64{s.videoBytes.Load(), s.videoPackets.Load(), s.audioBytes.Load(), s.audioPackets.Load()}
	}
	return out
}

// screenSnapshot returns each participant's screen bytes, packets, and lost packets.
func screenSnapshot(stats []*counters) [][3]int64 {
	out := make([][3]int64, len(stats))
	for i, s := range stats {
		out[i] = [3]int64{s.screenBytes.Load(), s.screenPackets.Load(), s.screenLost.Load()}
	}
	return out
}

// reportScreen prints what the viewers of load-0's screen received during secs seconds.
func reportScreen(stats []*counters, start [][3]int64, secs float64) {
	now := screenSnapshot(stats)
	var rates []int
	worstLoss := 0.0
	for i := 1; i < len(stats); i++ {
		bytes, packets, lost := now[i][0]-start[i][0], now[i][1]-start[i][1], now[i][2]-start[i][2]
		rates = append(rates, int(float64(bytes)*8/secs/1000))
		if total := packets + lost; total > 0 {
			worstLoss = max(worstLoss, float64(lost)/float64(total)*100)
		}
	}
	if len(rates) == 0 {
		return
	}
	slices.Sort(rates)
	fmt.Printf("screen sent at %d kbit/s; kbit/s per viewer: min %d, median %d, max %d; worst loss %.2f%%\n",
		screenBitrate/1000, rates[0], rates[len(rates)/2], rates[len(rates)-1], worstLoss)
}

// publisherAPI writes the mid and rid header extensions, without which the SFU cannot
// tell the simulcast encodings apart.
var publisherAPI = func() *webrtc.API {
	m := &webrtc.MediaEngine{}
	if err := sfu.RegisterCodecs(m); err != nil {
		panic(err)
	}
	if err := webrtc.ConfigureSimulcastExtensionHeaders(m); err != nil {
		panic(err)
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithSettingEngine(udp4Only()))
}()

// subscriberAPI matches publisherAPI without the simulcast extensions.
var subscriberAPI = func() *webrtc.API {
	m := &webrtc.MediaEngine{}
	if err := sfu.RegisterCodecs(m); err != nil {
		panic(err)
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithSettingEngine(udp4Only()))
}()

// udp4Only keeps each participant to a few host candidates, so hundreds of connections
// do not all probe every IPv6 and TCP address of the machine.
func udp4Only() webrtc.SettingEngine {
	se := webrtc.SettingEngine{}
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	return se
}

// participant publishes and subscribes in one room until ctx ends.
func participant(ctx context.Context, url, name string, view meeting, screen bool, c *counters) error {
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return fmt.Errorf("%s: dial: %w", name, err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(1 << 20)
	var wmu sync.Mutex
	send := func(m sfu.Message) error {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		return ws.Write(ctx, websocket.MessageText, data)
	}
	if err := send(sfu.Message{Type: "join", Room: view.room, Name: name}); err != nil {
		return err
	}

	p, err := publish(name, "l", "h")
	if err != nil {
		return err
	}
	defer func() { _ = p.pc.Close() }()
	if view.onDemand {
		p.upload = &c.upload
	}
	var sources map[string]string
	if screen {
		if err := p.addScreen(name); err != nil {
			return err
		}
		sources = map[string]string{"screen": "screen"}
	}
	sub, err := subscriberAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	defer func() { _ = sub.Close() }()
	sub.OnTrack(func(remote *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		c.receive(remote, receiver, view, func(layer int) error {
			if layer == 0 {
				return nil
			}
			m := sfu.Message{Type: "layer", ID: remote.StreamID(), Track: remote.ID(), Layer: &layer}
			if view.layer == "pinned" && layer == 1 {
				m.Priority = "pinned"
			}
			return send(m)
		})
	})
	errc := make(chan error, 1)
	go func() { errc <- signalling(ctx, ws, p, sub, send) }()
	sdp, err := p.offer()
	if err != nil {
		return err
	}
	if err := send(sfu.Message{Type: "offer", Target: "pub", SDP: sdp, Sources: sources}); err != nil {
		return err
	}
	return p.run(ctx, name, errc)
}

// publication is a participant's camera, in two simulcast encodings, and microphone.
type publication struct {
	upload    *cameraUpload
	pc        *webrtc.PeerConnection
	sender    *webrtc.RTPSender
	video     map[string]*webrtc.TrackLocalStaticRTP
	audio     *webrtc.TrackLocalStaticRTP
	connected chan struct{}
	rids      []string
	// screen is a screen share with one encoding and no rid, as the web client sends it.
	screen       *webrtc.TrackLocalStaticRTP
	screenSender *webrtc.RTPSender
}

// publish adds the camera with its encodings in the order of rids, and the microphone.
func publish(name string, rids ...string) (p *publication, err error) {
	pc, err := publisherAPI.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = pc.Close()
		}
	}()
	p = &publication{pc: pc, video: map[string]*webrtc.TrackLocalStaticRTP{}, connected: make(chan struct{}), rids: rids}
	for i, rid := range rids {
		t, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
			"camera", name, webrtc.WithRTPStreamID(rid))
		if err != nil {
			return nil, err
		}
		p.video[rid] = t
		if i == 0 {
			if p.sender, err = pc.AddTrack(t); err != nil {
				return nil, err
			}
		} else if err := p.sender.AddEncoding(t); err != nil {
			return nil, err
		}
	}
	if p.audio, err = webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "mic", name); err != nil {
		return nil, err
	}
	audio, err := pc.AddTrack(p.audio)
	if err != nil {
		return nil, err
	}
	go drainRTCP(audio.Read)
	// RTPSender.Read only services the first encoding. Each RID needs a
	// reader for Pion to answer NACKs on that layer.
	for _, rid := range rids {
		go drainRTCP(func(buf []byte) (int, interceptor.Attributes, error) {
			return p.sender.ReadSimulcast(buf, rid)
		})
	}
	var once sync.Once
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateConnected {
			once.Do(func() { close(p.connected) })
		}
	})
	return p, nil
}

// addScreen adds a screen share like the web client's: one VP8 encoding with no rid.
// Call it before offer.
func (p *publication) addScreen(name string) error {
	t, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000},
		"screen", name)
	if err != nil {
		return err
	}
	s, err := p.pc.AddTrack(t)
	if err != nil {
		return err
	}
	go drainRTCP(s.Read)
	p.screen, p.screenSender = t, s
	return nil
}

// Pion processes RTCP in its read interceptors. The load generator does
// not need to unmarshal the same packets a second time.
func drainRTCP(read func([]byte) (int, interceptor.Attributes, error)) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := read(buf); err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
				slog.Warn("RTCP reader stopped", "err", err)
			}
			return
		}
	}
}

// offer returns the publisher's offer with all its candidates.
func (p *publication) offer() (string, error) {
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(p.pc)
	if err := p.pc.SetLocalDescription(offer); err != nil {
		return "", err
	}
	<-gathered
	return p.pc.LocalDescription().SDP, nil
}

// run starts sending once the publisher connects, and returns when ctx ends or errc
// delivers the end of signalling.
func (p *publication) run(ctx context.Context, name string, errc <-chan error) error {
	select {
	case <-p.connected:
	case err := <-errc:
		return fmt.Errorf("%s: %w", name, err)
	case <-time.After(20 * time.Second):
		return fmt.Errorf("%s: publisher did not connect within 20 s", name)
	}
	mid, rid, err := extensionIDs(p.sender)
	if err != nil {
		return err
	}
	transceiverMid := ""
	for _, t := range p.pc.GetTransceivers() {
		if t.Sender() == p.sender {
			transceiverMid = t.Mid()
		}
	}
	go sendAudio(ctx, p.audio)
	videoErr := make(chan error, len(p.rids)+1)
	startVideo := func(track *webrtc.TrackLocalStaticRTP, rate int, ids simulcastIDs, layer *cameraEncoding) {
		go func() {
			if err := sendVideo(ctx, track, rate, ids, layer); err != nil {
				videoErr <- err
			}
		}()
	}
	// Galene orders simulcast tracks by the arrival of their first packets, so the
	// encodings start half a second apart, in the order of rids.
	for i, r := range p.rids {
		if i > 0 {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return nil
			}
		}
		bitrate := lowBitrate
		if r == "h" {
			bitrate = highBitrate
		}
		var layer *cameraEncoding
		if p.upload != nil {
			layer = &p.upload.layers[i]
		}
		startVideo(p.video[r], bitrate, simulcastIDs{mid, rid, transceiverMid, r}, layer)
	}
	if p.screen != nil {
		screenMidID, err := midExtension(p.screenSender)
		if err != nil {
			return err
		}
		screenMid := ""
		for _, t := range p.pc.GetTransceivers() {
			if t.Sender() == p.screenSender {
				screenMid = t.Mid()
			}
		}
		startVideo(p.screen, screenBitrate, simulcastIDs{midID: screenMidID, mid: screenMid}, nil)
	}
	select {
	case err := <-videoErr:
		return fmt.Errorf("%s: send video: %w", name, err)
	case err := <-errc:
		return fmt.Errorf("%s: %w", name, err)
	case <-ctx.Done():
		return nil
	}
}

type sequenceGaps struct {
	last     uint16
	received uint64
}

// add returns the change in missing packets. A late packet can fill a gap
// only once within Pion's 64-packet SRTP replay window.
func (g *sequenceGaps) add(seq uint16) int64 {
	if g.received == 0 {
		// We cannot count packets from before the first one we saw.
		g.last, g.received = seq, ^uint64(0)
		return 0
	}
	step := int16(seq - g.last)
	if step > 0 {
		g.received = g.received<<step | 1
		g.last = seq
		return int64(step - 1)
	}
	if bit := uint64(1) << (g.last - seq); bit != 0 && g.received&bit == 0 {
		g.received |= bit
		return -1
	}
	return 0
}

// receive counts what remote delivers until it ends. For a video track it first calls
// show with the requested layer, or -1 for a hidden camera.
func (c *counters) receive(remote *webrtc.TrackRemote, receiver *webrtc.RTPReceiver, view meeting, show func(layer int) error) {
	// Sender reports supply the timestamps that subscribers echo for RTT.
	go drainRTCP(receiver.Read)
	isVideo := remote.Kind() == webrtc.RTPCodecTypeVideo
	isScreen := isVideo && strings.HasSuffix(remote.StreamID(), "-screen")
	var perTrack *videoTrack
	var mic *atomic.Int64
	lost := &audioLost
	if isVideo {
		perTrack = c.video(remote.StreamID(), isScreen, view.visible)
		if err := show(perTrack.layer(view.layer)); err != nil {
			c.requestFailed.Store(true)
			slog.Warn("cannot request camera layer", "stream", remote.StreamID(), "err", err)
		}
		lost = &videoLost
	} else {
		mic = c.audio(remote.StreamID())
	}
	buf := make([]byte, 1500)
	var pkt rtp.Packet
	var gaps sequenceGaps
	for {
		n, _, err := remote.Read(buf)
		if err != nil {
			return
		}
		if pkt.Unmarshal(buf[:n]) == nil {
			if !isVideo {
				audioDelay.observe(pkt.Payload, time.Since(audioStart))
			}
			if gap := gaps.add(pkt.SequenceNumber); gap != 0 {
				lost.Add(gap)
				if isScreen {
					c.screenLost.Add(gap)
				}
			}
		}
		if isScreen {
			c.screenBytes.Add(int64(n))
			c.screenPackets.Add(1)
		}
		if isVideo {
			perTrack.bytes.Add(int64(n))
			c.videoBytes.Add(int64(n))
			c.videoPackets.Add(1)
		} else {
			mic.Add(1)
			c.audioBytes.Add(int64(n))
			c.audioPackets.Add(1)
		}
	}
}

// signalling applies the server's answers and subscriber offers until the connection ends.
func signalling(ctx context.Context, ws *websocket.Conn, pub *publication, sub *webrtc.PeerConnection, send func(sfu.Message) error) error {
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		var m sfu.Message
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		switch m.Type {
		case "layers":
			if pub.upload != nil {
				pub.upload.update(m.Track, m.Layers)
			}
		case "answer":
			if err := pub.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: m.SDP}); err != nil {
				return err
			}
		case "offer":
			if err := sub.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: m.SDP}); err != nil {
				return err
			}
			answer, err := sub.CreateAnswer(nil)
			if err != nil {
				return err
			}
			gathered := webrtc.GatheringCompletePromise(sub)
			if err := sub.SetLocalDescription(answer); err != nil {
				return err
			}
			<-gathered
			if err := send(sfu.Message{Type: "answer", Target: "sub", SDP: sub.LocalDescription().SDP}); err != nil {
				return err
			}
		case "error":
			return errors.New(m.Error)
		}
	}
}

var videoLost, audioLost atomic.Int64

// sentPackets counts video packets the publishers wrote, for comparing with what arrives.
var sentPackets atomic.Int64

// simulcastIDs are the header extension IDs and values that tell the SFU which media
// section and encoding a packet belongs to. Browsers write them; pion does not.
type simulcastIDs struct {
	midID, ridID uint8
	mid, rid     string
}

func extensionIDs(sender *webrtc.RTPSender) (mid, rid uint8, err error) {
	for _, e := range sender.GetParameters().HeaderExtensions {
		switch e.URI {
		case "urn:ietf:params:rtp-hdrext:sdes:mid":
			mid = uint8(e.ID) //nolint:gosec // IDs are 1 to 14.
		case "urn:ietf:params:rtp-hdrext:sdes:rtp-stream-id":
			rid = uint8(e.ID) //nolint:gosec // IDs are 1 to 14.
		}
	}
	if mid == 0 || rid == 0 {
		return 0, 0, errors.New("the publisher negotiated no mid or rid header extension")
	}
	return mid, rid, nil
}

// midExtension returns the ID of the mid header extension a sender negotiated.
func midExtension(sender *webrtc.RTPSender) (uint8, error) {
	for _, e := range sender.GetParameters().HeaderExtensions {
		if e.URI == "urn:ietf:params:rtp-hdrext:sdes:mid" {
			return uint8(e.ID), nil //nolint:gosec // IDs are 1 to 14.
		}
	}
	return 0, errors.New("the publisher negotiated no mid header extension")
}

// sendVideo writes VP8 packets carrying bitrate bits per second at fps frames per second.
// Their payload is filler behind a valid payload descriptor, which is all the SFU reads.
func sendVideo(ctx context.Context, track *webrtc.TrackLocalStaticRTP, bitrate int, ids simulcastIDs, layer *cameraEncoding) error {
	v := videoSource{write: track.WriteRTP, frameBytes: bitrate / 8 / fps, layer: layer}
	v.pkt.Version = 2
	if err := v.pkt.SetExtension(ids.midID, []byte(ids.mid)); err != nil {
		return err
	}
	if ids.ridID != 0 {
		if err := v.pkt.SetExtension(ids.ridID, []byte(ids.rid)); err != nil {
			return err
		}
	}
	tick := time.NewTicker(time.Second / fps)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-tick.C:
			if err := v.frame(now); err != nil {
				return err
			}
		}
	}
}

type videoSource struct {
	write      func(*rtp.Packet) error
	frameBytes int
	layer      *cameraEncoding
	pkt        rtp.Packet
	payload    [maxPayload]byte
	pid        uint16
	lastKey    time.Time
}

func (v *videoSource) frame(now time.Time) error {
	pkt, payload := &v.pkt, v.payload[:]
	defer func() { pkt.Timestamp += 90000 / fps }()
	if v.layer != nil && v.layer.paused.Load() {
		// Keep the media clock running. Resume on a keyframe without a sequence gap.
		v.lastKey = time.Time{}
		return nil
	}
	key := now.Sub(v.lastKey) >= keyframeGap
	if key {
		v.lastKey = now
	}
	size := v.frameBytes
	if key {
		size *= 4
	}
	for first := true; size > 0; first = false {
		n := min(size, maxPayload-4)
		size -= n
		// X and S bits with partition 0; I bit with a 15-bit PictureID.
		payload[0] = 0x80
		if first {
			payload[0] |= 0x10
		}
		payload[1] = 0x80
		payload[2] = 0x80 | byte(v.pid>>8)
		payload[3] = byte(v.pid)
		// The first payload byte of a frame has P = 0 on keyframes.
		payload[4] = 0x01
		if key {
			payload[4] = 0x00
		}
		pkt.Marker = size == 0
		pkt.Payload = payload[:4+n]
		if err := v.write(pkt); err != nil {
			return err
		}
		sentPackets.Add(1)
		pkt.SequenceNumber++
	}
	if v.layer != nil {
		v.layer.sent.Store(true)
	}
	v.pid = (v.pid + 1) & 0x7fff
	return nil
}

func sendAudio(ctx context.Context, track *webrtc.TrackLocalStaticRTP) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	payload := make([]byte, audioBytes)
	payload[0] = 0xfc // Opus CELT fullband 20 ms, one frame
	pkt := &rtp.Packet{Header: rtp.Header{Version: 2}, Payload: payload}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			stampAudio(payload, time.Since(audioStart))
			if err := track.WriteRTP(pkt); err != nil {
				audioWriteErrors.Add(1)
			} else {
				audioSent.Add(1)
			}
			pkt.SequenceNumber++
			pkt.Timestamp += 960
		}
	}
}

// galeneMessage holds the fields of Galene's protocol, version 2, that the load uses.
type galeneMessage struct {
	Type      string                   `json:"type"`
	Version   []string                 `json:"version,omitempty"`
	Kind      string                   `json:"kind,omitempty"`
	Error     string                   `json:"error,omitempty"`
	Id        string                   `json:"id,omitempty"`
	Group     string                   `json:"group,omitempty"`
	Username  *string                  `json:"username,omitempty"`
	Password  string                   `json:"password,omitempty"`
	Label     string                   `json:"label,omitempty"`
	SDP       string                   `json:"sdp,omitempty"`
	Candidate *webrtc.ICECandidateInit `json:"candidate,omitempty"`
	Request   any                      `json:"request,omitempty"`
	Value     any                      `json:"value,omitempty"`
}

// galeneParticipant is participant speaking Galene's protocol.
func galeneParticipant(ctx context.Context, url, name string, view meeting, c *counters) error {
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return fmt.Errorf("%s: dial: %w", name, err)
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(1 << 20)
	var wmu sync.Mutex
	send := func(m galeneMessage) error {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		return ws.Write(ctx, websocket.MessageText, data)
	}
	// Galene forwards the first simulcast track for "video" and the last for "video-low".
	video := "video-low"
	if view.layer == "high" {
		video = "video"
	}
	for _, m := range []galeneMessage{
		{Type: "handshake", Version: []string{"2"}, Id: name},
		{Type: "join", Kind: "join", Group: view.room, Username: &name, Password: "load"},
		{Type: "request", Request: map[string][]string{"": {"audio", video}}},
	} {
		if err := send(m); err != nil {
			return err
		}
	}
	// Galene's own client lists the high encoding first.
	p, err := publish(name, "h", "l")
	if err != nil {
		return err
	}
	defer func() { _ = p.pc.Close() }()
	s := &galeneSession{
		ws: ws, send: send, counters: c, view: view,
		upID: name, up: p.pc,
		down:    map[string]*webrtc.PeerConnection{},
		pending: map[string][]webrtc.ICECandidateInit{},
	}
	errc := make(chan error, 1)
	go func() { errc <- s.signalling(ctx) }()
	sdp, err := p.offer()
	if err != nil {
		return err
	}
	if err := send(galeneMessage{Type: "offer", Id: name, Label: "camera", SDP: sdp}); err != nil {
		return err
	}
	return p.run(ctx, name, errc)
}

// galeneSession is the signalling state of one Galene client. Galene gives each
// subscription its own peer connection and trickles candidates, which can arrive before
// the description they belong to. Only the signalling goroutine touches down and pending.
type galeneSession struct {
	ws       *websocket.Conn
	send     func(galeneMessage) error
	counters *counters
	view     meeting
	upID     string
	up       *webrtc.PeerConnection
	down     map[string]*webrtc.PeerConnection
	pending  map[string][]webrtc.ICECandidateInit
}

func (s *galeneSession) signalling(ctx context.Context) error {
	defer func() {
		for _, pc := range s.down {
			_ = pc.Close()
		}
	}()
	for {
		_, data, err := s.ws.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		var m galeneMessage
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if err := s.handle(m); err != nil {
			return err
		}
	}
}

func (s *galeneSession) handle(m galeneMessage) error {
	switch m.Type {
	case "joined":
		if m.Kind == "fail" || m.Kind == "redirect" {
			return fmt.Errorf("join %s: %s %v", m.Kind, m.Error, m.Value)
		}
	case "usermessage":
		switch m.Kind {
		case "error":
			return fmt.Errorf("galene: %v", m.Value)
		case "warning":
			slog.Warn("galene", "message", m.Value)
		}
	case "ping":
		return s.send(galeneMessage{Type: "pong"})
	case "answer":
		if m.Id != s.upID {
			return fmt.Errorf("answer for unknown connection %q", m.Id)
		}
		if err := s.up.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: m.SDP}); err != nil {
			return err
		}
		return s.flush(m.Id, s.up)
	case "offer":
		return s.subscribe(m.Id, m.SDP)
	case "ice":
		pc := s.down[m.Id]
		if m.Id == s.upID {
			pc = s.up
		}
		if m.Id == "" || m.Candidate == nil {
			return fmt.Errorf("bad candidate for connection %q", m.Id)
		}
		if pc == nil || pc.RemoteDescription() == nil {
			s.pending[m.Id] = append(s.pending[m.Id], *m.Candidate)
			return nil
		}
		return pc.AddICECandidate(*m.Candidate)
	case "close":
		delete(s.pending, m.Id)
		pc := s.down[m.Id]
		if pc == nil {
			// Galene also closes connections it never offered, such as one to a
			// publisher without tracks yet, and its own client ignores those.
			return nil
		}
		delete(s.down, m.Id)
		return pc.Close()
	case "abort", "renegotiate":
		return fmt.Errorf("galene sent %s for connection %q", m.Type, m.Id)
	}
	return nil
}

// subscribe answers Galene's offer of another participant's tracks.
func (s *galeneSession) subscribe(id, sdp string) error {
	pc := s.down[id]
	if pc == nil {
		var err error
		if pc, err = subscriberAPI.NewPeerConnection(webrtc.Configuration{}); err != nil {
			return err
		}
		s.down[id] = pc
		pc.OnTrack(func(remote *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
			s.counters.receive(remote, receiver, s.view, func(layer int) error {
				switch {
				case layer == -1:
					return s.send(galeneMessage{Type: "requestStream", Id: id, Request: []string{"audio"}})
				case s.view.layer == "pinned" && layer == 1:
					return s.send(galeneMessage{Type: "requestStream", Id: id, Request: []string{"audio", "video"}})
				}
				return nil
			})
		})
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		return err
	}
	if err := s.flush(id, pc); err != nil {
		return err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return err
	}
	<-gathered
	return s.send(galeneMessage{Type: "answer", Id: id, SDP: pc.LocalDescription().SDP})
}

func (s *galeneSession) flush(id string, pc *webrtc.PeerConnection) error {
	for _, c := range s.pending[id] {
		if err := pc.AddICECandidate(c); err != nil {
			return err
		}
	}
	delete(s.pending, id)
	return nil
}
