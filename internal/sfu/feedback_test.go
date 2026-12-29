package sfu

import (
	"testing"
	"time"

	"github.com/pion/rtcp"
)

func TestReceiverReportRTT(t *testing.T) {
	// The middle 32 bits of NTP wrap just before this sample.
	now := time.Unix(1<<32-2208988800, 125*time.Millisecond.Nanoseconds())
	r := rtcp.ReceptionReport{LastSenderReport: 0xffffc000, Delay: 1 << 13}
	if got := reportRTT(now, r); got != 250*time.Millisecond {
		t.Errorf("RTT across wrap = %v, want 250ms", got)
	}
	r.LastSenderReport = 0
	if got := reportRTT(now, r); got >= 0 {
		t.Errorf("RTT without a sender report = %v", got)
	}
	r.LastSenderReport = 1
	if got := reportRTT(now, r); got >= 0 {
		t.Errorf("negative RTT reported as %v", got)
	}
}

func TestVideoReception(t *testing.T) {
	stats := &traffic{}
	d := &downTrack{ssrc: 7, stats: stats}
	now := time.Unix(1<<32-2208988800, 0)
	if got := stats.videoLossPercent(); got >= 0 {
		t.Errorf("loss with no reports = %v", got)
	}
	d.noteReports([]rtcp.ReceptionReport{
		{SSRC: 8, LastSequenceNumber: 1, FractionLost: 255},
		{SSRC: 7, LastSequenceNumber: 0xfffffffc},
	}, now)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7, LastSequenceNumber: 0, FractionLost: 128}}, now)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7, LastSequenceNumber: 0, FractionLost: 255}}, now)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7, LastSequenceNumber: 0xffffffff}}, now)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7, LastSequenceNumber: 16}}, now)
	// Four packets at 50% loss, then sixteen without loss.
	if got := stats.videoLossPercent(); got != 10 {
		t.Errorf("video loss = %v%%, want 10%%", got)
	}
}

func TestEmptyReportsDoNotSetTheSequenceBaseline(t *testing.T) {
	stats := &traffic{}
	d := &downTrack{ssrc: 7, stats: stats}
	now := time.Unix(1<<32-2208988800, 0)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7}}, now)
	d.noteReports([]rtcp.ReceptionReport{{SSRC: 7, LastSequenceNumber: 50000}}, now)
	if stats.videoLossPercent() != -1 || stats.videoRTTMillis() != -1 {
		t.Fatal("an empty report or a missing sender timestamp contributed a sample")
	}
	d.noteReports([]rtcp.ReceptionReport{{
		SSRC: 7, LastSequenceNumber: 50008, FractionLost: 64, LastSenderReport: 0xffffe000,
	}}, now)
	if loss, rtt := stats.videoLossPercent(), stats.videoRTTMillis(); loss != 25 || rtt != 125 {
		t.Errorf("loss = %v%%, RTT = %dms, want 25%% and 125ms", loss, rtt)
	}
}

func TestREMBForMultipleStreams(t *testing.T) {
	stats := &traffic{}
	first := &downTrack{ssrc: 1, stats: stats}
	second := &downTrack{ssrc: 2, stats: stats}
	estimate := &rtcp.ReceiverEstimatedMaximumBitrate{SSRCs: []uint32{1, 2}, Bitrate: 1_500_000}
	first.noteREMB(estimate)
	first.noteREMB(&rtcp.ReceiverEstimatedMaximumBitrate{SSRCs: []uint32{1}, Bitrate: 900_000})
	second.noteREMB(estimate)
	if got := stats.rembKbps.Load(); got != 900 {
		t.Errorf("subscriber estimate = %d kbit/s, want 900", got)
	}
}
