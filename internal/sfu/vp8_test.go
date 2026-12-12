package sfu

import (
	"bytes"
	"testing"
)

func TestParseVP8(t *testing.T) {
	tests := []struct {
		name     string
		in       []byte
		keyframe bool
		pid      uint16
		pidLong  bool
		tl0At    int
	}{
		// X=1 S=1, I=1 L=1 T=1, PictureID 0x1234 (15 bits), TL0PICIDX 7, TID byte, then P=0.
		{"keyframe with long PictureID", []byte{0x90, 0xe0, 0x92, 0x34, 0x07, 0x20, 0x00}, true, 0x1234, true, 4},
		// Same descriptor, payload header has P=1.
		{"interframe", []byte{0x90, 0xe0, 0x92, 0x34, 0x07, 0x20, 0x01}, false, 0x1234, true, 4},
		// X=1 S=1, I=1 only, 7-bit PictureID 0x45.
		{"short PictureID", []byte{0x90, 0x80, 0x45, 0x00}, true, 0x45, false, -1},
		// X=0 S=1: no extension fields.
		{"no extensions", []byte{0x10, 0x00}, true, 0, false, -1},
		// S=0: a continuation packet is never the start of a keyframe.
		{"continuation", []byte{0x80, 0x80, 0x45, 0x00}, false, 0x45, false, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, keyframe, ok := parseVP8(tt.in)
			if !ok {
				t.Fatalf("parseVP8(% x) ok = false", tt.in)
			}
			if keyframe != tt.keyframe || d.pid != tt.pid || d.pidLong != tt.pidLong || d.tl0At != tt.tl0At {
				t.Errorf("parseVP8(% x) = keyframe %v pid %#x long %v tl0At %d, want %v %#x %v %d",
					tt.in, keyframe, d.pid, d.pidLong, d.tl0At, tt.keyframe, tt.pid, tt.pidLong, tt.tl0At)
			}
		})
	}
}

func TestParseVP8RejectsTruncated(t *testing.T) {
	for _, in := range [][]byte{nil, {0x90}, {0x90, 0x80}, {0x90, 0x80, 0x92}, {0x90, 0xc0, 0x45}} {
		if _, _, ok := parseVP8(in); ok {
			t.Errorf("parseVP8(% x) ok = true, want false", in)
		}
	}
}

func TestVP8Rewrite(t *testing.T) {
	b := []byte{0x90, 0xe0, 0x92, 0x34, 0x07, 0x20, 0x00}
	d, _, _ := parseVP8(b)
	d.rewrite(b, 0x0abc, 0x99)
	want := []byte{0x90, 0xe0, 0x8a, 0xbc, 0x99, 0x20, 0x00}
	if !bytes.Equal(b, want) {
		t.Errorf("rewrite gave % x, want % x", b, want)
	}

	short := []byte{0x90, 0x80, 0x45, 0x00}
	d, _, _ = parseVP8(short)
	d.rewrite(short, 0x1ff, 0)
	if short[2] != 0x7f {
		t.Errorf("short PictureID rewrite gave %#x, want 0x7f", short[2])
	}
}
