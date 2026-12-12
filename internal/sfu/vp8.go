package sfu

// vp8Descriptor locates the fields of a VP8 payload descriptor (RFC 7741 section 4.2)
// that change when a forwarded stream switches between simulcast encodings.
type vp8Descriptor struct {
	// pidAt is the byte offset of the PictureID, or -1 when it is absent.
	pidAt   int
	pidLong bool
	pid     uint16
	// tl0At is the byte offset of TL0PICIDX, or -1 when it is absent.
	tl0At int
	tl0   uint8
}

// parseVP8 reads the payload descriptor at the start of b and reports whether the
// packet starts a keyframe. ok is false when b is too short for the fields it declares.
func parseVP8(b []byte) (d vp8Descriptor, keyframe, ok bool) {
	d.pidAt, d.tl0At = -1, -1
	if len(b) < 1 {
		return d, false, false
	}
	x := b[0]&0x80 != 0
	start := b[0]&0x10 != 0
	partition := b[0] & 0x07
	i := 1
	if x {
		if len(b) < 2 {
			return d, false, false
		}
		ext := b[1]
		i = 2
		if ext&0x80 != 0 {
			if len(b) < i+1 {
				return d, false, false
			}
			d.pidAt = i
			if b[i]&0x80 != 0 {
				if len(b) < i+2 {
					return d, false, false
				}
				d.pidLong = true
				d.pid = uint16(b[i]&0x7f)<<8 | uint16(b[i+1])
				i += 2
			} else {
				d.pid = uint16(b[i] & 0x7f)
				i++
			}
		}
		if ext&0x40 != 0 {
			if len(b) < i+1 {
				return d, false, false
			}
			d.tl0At = i
			d.tl0 = b[i]
			i++
		}
		if ext&0x30 != 0 {
			i++
		}
	}
	if len(b) <= i {
		return d, false, false
	}
	// The P bit of the VP8 payload header is 0 on keyframes (RFC 6386 section 9.1).
	keyframe = start && partition == 0 && b[i]&0x01 == 0
	return d, keyframe, true
}

// rewrite writes pid and tl0 into b, which must hold the descriptor d was parsed from.
func (d *vp8Descriptor) rewrite(b []byte, pid uint16, tl0 uint8) {
	if d.pidAt >= 0 {
		if d.pidLong {
			b[d.pidAt] = 0x80 | byte(pid>>8)&0x7f
			b[d.pidAt+1] = byte(pid)
		} else {
			b[d.pidAt] = byte(pid) & 0x7f
		}
	}
	if d.tl0At >= 0 {
		b[d.tl0At] = tl0
	}
}

// pidMask is the range of a PictureID field of the given width.
func pidMask(long bool) uint16 {
	if long {
		return 0x7fff
	}
	return 0x7f
}
