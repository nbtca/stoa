package sfu

import (
	"log/slog"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"
)

// traffic counts one participant's media. Forwarding goroutines use the
// atomic counters, and the subscriber's queue aggregates receiver reports.
type traffic struct {
	receivedPackets, receivedBytes atomic.Int64
	sentPackets, sentBytes         atomic.Int64
	// resent counts packets sent again after the subscriber reported them lost.
	resent atomic.Int64
	// Video receiver reports cover different numbers of packets per stream.
	reportedPackets, lost256 uint64
	rttSum                   time.Duration
	rttCount                 int64
	rembKbps, rembAt         atomic.Int64
}

// logSession writes one line when a participant leaves, enough to tell how their
// connection went without logging per packet.
func (p *participant) logSession() {
	secs := time.Since(p.joinedAt).Seconds()
	kbps := func(bytes int64) float64 {
		if secs <= 0 {
			return 0
		}
		return float64(int(float64(bytes)*8/secs/100)) / 10
	}
	sent := p.stats.sentPackets.Load()
	resentPct := 0.0
	if sent > 0 {
		resentPct = float64(p.stats.resent.Load()) * 100 / float64(sent)
	}
	slog.Info("participant left",
		"room", p.room.name,
		"peer", p.id,
		"guest", p.access.User == "",
		"seconds", int(secs),
		"transport", transport(p.pub, p.sub),
		"rtt_ms", rttMillis(p.pub, p.sub),
		"in_kbps", kbps(p.stats.receivedBytes.Load()),
		"out_kbps", kbps(p.stats.sentBytes.Load()),
		"resent_pct", float64(int(resentPct*10))/10,
		"video_rr_rtt_ms", p.stats.videoRTTMillis(),
		"video_rr_loss_pct", p.stats.videoLossPercent(),
		"remb_kbps", p.stats.rembKbps.Load(),
	)
}

// transport names the protocol of the first connected of pcs: udp, tcp, or none.
func transport(pcs ...*webrtc.PeerConnection) string {
	for _, pc := range pcs {
		if pc == nil {
			continue
		}
		pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
		if err == nil && pair != nil {
			return pair.Local.Protocol.String()
		}
	}
	return "none"
}

// rttMillis is the round-trip time of the first connected of pcs, or -1 when unknown.
func rttMillis(pcs ...*webrtc.PeerConnection) int {
	for _, pc := range pcs {
		if pc == nil {
			continue
		}
		if st, ok := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePairStats(); ok && st.CurrentRoundTripTime > 0 {
			return int(st.CurrentRoundTripTime * 1000)
		}
	}
	return -1
}

// totals counts all media the server forwards, for the periodic load summary.
var totals traffic

// summaryInterval is how often the server logs its load: about 1,400 lines a day.
const summaryInterval = time.Minute

// logLoad writes one line per interval with rooms, people, media rates, CPU, and memory,
// until done is closed. It logs nothing while the server is idle.
func (s *Server) logLoad(done <-chan struct{}) {
	tick := time.NewTicker(summaryInterval)
	defer tick.Stop()
	var lastIn, lastOut, lastResent int64
	lastCPU := cpuTime()
	last := time.Now()
	for {
		select {
		case <-done:
			return
		case now := <-tick.C:
			s.mu.Lock()
			rooms, people := len(s.rooms), 0
			for _, n := range s.members {
				people += n
			}
			s.mu.Unlock()
			in, out, resent := totals.receivedBytes.Load(), totals.sentBytes.Load(), totals.resent.Load()
			cpu := cpuTime()
			secs := now.Sub(last).Seconds()
			if people > 0 || in != lastIn {
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				slog.Info("load",
					"rooms", rooms,
					"people", people,
					"in_kbps", int64(float64(in-lastIn)*8/1000/secs),
					"out_kbps", int64(float64(out-lastOut)*8/1000/secs),
					"resent", resent-lastResent,
					"cpu_pct", int((cpu-lastCPU).Seconds()*100/secs),
					"heap_mb", m.HeapInuse>>20,
					"sys_mb", m.Sys>>20,
					"goroutines", runtime.NumGoroutine(),
				)
			}
			lastIn, lastOut, lastResent, lastCPU, last = in, out, resent, cpu, now
		}
	}
}

// cpuTime is the CPU time this process has used, user and system.
func cpuTime() time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
