// Package record writes each recorded audio track to an Ogg/Opus file, without transcoding.
package record

import (
	"encoding/binary"
	"io"
)

// oggCRC is the CRC-32 Ogg uses: polynomial 0x04c11db7, no reflection, no final XOR.
var oggCRC = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
}()

const (
	pageBOS = 0x02
	pageEOS = 0x04
)

// oggStream writes one logical Ogg stream with each packet on its own page. That costs
// 27 bytes plus the segment table per packet, about 2 kbit/s at 50 packets a second, and
// keeps every page complete on disk when the process dies.
type oggStream struct {
	w      io.Writer
	serial uint32
	seq    uint32
	buf    []byte
}

// page writes packet as one page with the given flags and granule position.
// Packets must be shorter than 255*255 bytes, which every Opus packet is.
func (s *oggStream) page(packet []byte, flags byte, granule uint64) error {
	segments := len(packet)/255 + 1
	b := s.buf[:0]
	b = append(b, "OggS"...)
	b = append(b, 0, flags)
	b = binary.LittleEndian.AppendUint64(b, granule)
	b = binary.LittleEndian.AppendUint32(b, s.serial)
	b = binary.LittleEndian.AppendUint32(b, s.seq)
	b = append(b, 0, 0, 0, 0, byte(segments))
	for range segments - 1 {
		b = append(b, 255)
	}
	b = append(b, byte(len(packet)%255))
	b = append(b, packet...)
	var crc uint32
	for _, c := range b {
		crc = crc<<8 ^ oggCRC[byte(crc>>24)^c]
	}
	binary.LittleEndian.PutUint32(b[22:], crc)
	s.buf = b
	s.seq++
	_, err := s.w.Write(b)
	return err
}
