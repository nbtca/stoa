package record

import (
	"encoding/binary"
	"errors"
)

// opusSamples returns the duration of an Opus packet in 48 kHz samples, from its TOC
// byte and frame count (RFC 6716 section 3.1).
func opusSamples(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, errors.New("empty Opus packet")
	}
	frames := 1
	switch p[0] & 3 {
	case 1, 2:
		frames = 2
	case 3:
		if len(p) < 2 {
			return 0, errors.New("opus packet has no frame count")
		}
		frames = int(p[1] & 0x3f)
	}
	n := frameSamples(p[0]>>3) * frames
	if n > maxPacketSamples {
		return 0, errors.New("opus packet is longer than 120 ms")
	}
	return n, nil
}

const maxPacketSamples = 5760

// frameSamples is the frame duration of an Opus configuration number, in 48 kHz samples.
func frameSamples(config byte) int {
	switch {
	case config < 12: // SILK: 10, 20, 40, 60 ms
		return [4]int{480, 960, 1920, 2880}[config&3]
	case config < 16: // Hybrid: 10, 20 ms
		return [2]int{480, 960}[config&1]
	default: // CELT: 2.5, 5, 10, 20 ms
		return [4]int{120, 240, 480, 960}[config&3]
	}
}

// Fullband CELT configurations with 20 ms and 2.5 ms frames.
const (
	celt20ms  = 31
	celt2_5ms = 28
)

// emptyFrames is a code 3 packet of n zero-length frames of configuration config,
// which a decoder fills with packet loss concealment.
func emptyFrames(config, stereo byte, n int) []byte {
	return []byte{config<<3 | stereo | 3, byte(n)}
}

// opusGap returns packets that cover samples of missing audio, as RFC 7845 section 4.1
// asks a muxer to write for gaps in a live stream. They keep the configuration of prev,
// the last packet written, and cover what its frame size does not divide with CELT
// frames. A remainder under 2.5 ms cannot be represented and is left out, as the RFC allows.
func opusGap(prev []byte, samples int) [][]byte {
	config, stereo := prev[0]>>3, prev[0]&4
	var out [][]byte
	fill := func(config byte) {
		frame := frameSamples(config)
		for samples >= frame {
			n := min(samples/frame, maxPacketSamples/frame, 48)
			out = append(out, emptyFrames(config, stereo, n))
			samples -= n * frame
		}
	}
	fill(config)
	fill(celt20ms)
	fill(celt2_5ms)
	return out
}

// preSkip is the decoder delay to discard at the start, in 48 kHz samples. 312 is what
// libopus reports for its default encoder, which is what browsers use.
const preSkip = 312

// opusHead is the identification header (RFC 7845 section 5.1) for one stream with
// channel mapping family 0.
func opusHead(channels byte) []byte {
	b := append([]byte("OpusHead"), 1, channels)
	b = binary.LittleEndian.AppendUint16(b, preSkip)
	b = binary.LittleEndian.AppendUint32(b, 48000)
	b = binary.LittleEndian.AppendUint16(b, 0)
	return append(b, 0)
}

// opusTags is the comment header (RFC 7845 section 5.2), with comments as KEY=value strings.
func opusTags(comments ...string) []byte {
	const vendor = "stoa"
	b := []byte("OpusTags")
	b = binary.LittleEndian.AppendUint32(b, uint32(len(vendor)))
	b = append(b, vendor...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(comments)))
	for _, c := range comments {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(c)))
		b = append(b, c...)
	}
	return b
}
