package sfu

import (
	"math"
	"time"

	"github.com/pion/rtcp"
)

// reportRTT subtracts the receiver's wait from the time since our sender
// report (RFC 3550 §6.4.1). A negative result means there is no usable sample.
func reportRTT(now time.Time, r rtcp.ReceptionReport) time.Duration {
	if r.LastSenderReport == 0 {
		return -1
	}
	// The middle 32 NTP bits count 1/65536 seconds and wrap every 65536 s.
	const ntpEpoch = 2208988800
	fraction := int64(now.Nanosecond()) * (1 << 16) / int64(time.Second)
	arrival := uint32((now.Unix()+ntpEpoch)<<16 | fraction)
	ticks := int32(arrival - r.LastSenderReport - r.Delay)
	return time.Duration(ticks) * time.Second / (1 << 16)
}

func (d *downTrack) noteReports(reports []rtcp.ReceptionReport, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range reports {
		// Pion delivers the whole compound packet to every SSRC it names.
		if r.SSRC != d.ssrc {
			continue
		}
		step := r.LastSequenceNumber - d.lastReport
		if !d.haveReport {
			if r.LastSequenceNumber == 0 && r.LastSenderReport == 0 {
				continue
			}
			step = 0
		} else if int32(step) <= 0 {
			continue
		}
		d.haveReport, d.lastReport = true, r.LastSequenceNumber
		d.stats.addReport(step, r.FractionLost, reportRTT(now, r))
	}
}

func (s *traffic) addReport(packets uint32, loss uint8, rtt time.Duration) {
	s.reportedPackets += uint64(packets)
	s.lost256 += uint64(packets) * uint64(loss)
	if rtt >= 0 {
		s.rttSum += rtt
		s.rttCount++
	}
}

// REMB is one estimate for the group of SSRCs. Only its first sender records it.
func (d *downTrack) noteREMB(r *rtcp.ReceiverEstimatedMaximumBitrate) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(r.SSRCs) > 0 && r.SSRCs[0] == d.ssrc && r.Bitrate >= 0 && r.Bitrate < 1<<63 {
		d.stats.rembKbps.Store(int64(r.Bitrate / 1000))
		d.stats.rembAt.Store(time.Now().UnixNano())
	}
}

func (s *traffic) videoLossPercent() float64 {
	if s.reportedPackets == 0 {
		return -1
	}
	return math.Round(float64(s.lost256)*10000/(256*float64(s.reportedPackets))) / 100
}

func (s *traffic) videoRTTMillis() int64 {
	if s.rttCount == 0 {
		return -1
	}
	return s.rttSum.Milliseconds() / s.rttCount
}
