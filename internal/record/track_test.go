package record

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// readOgg returns the packets of the single logical stream in an Ogg file, with the
// granule position and flags of the page each one ends on. It checks every CRC.
type oggPacket struct {
	data    []byte
	granule uint64
	flags   byte
}

func readOgg(t *testing.T, path string) []oggPacket {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []oggPacket
	var cur []byte
	for len(b) > 0 {
		if len(b) < 27 || string(b[:4]) != "OggS" {
			t.Fatalf("bad page header at %d bytes from the end", len(b))
		}
		n := int(b[26])
		size := 27 + n
		for _, s := range b[27 : 27+n] {
			size += int(s)
		}
		page := append([]byte(nil), b[:size]...)
		want := binary.LittleEndian.Uint32(page[22:])
		binary.LittleEndian.PutUint32(page[22:], 0)
		var crc uint32
		for _, c := range page {
			crc = crc<<8 ^ oggCRC[byte(crc>>24)^c]
		}
		if crc != want {
			t.Fatalf("page CRC = %08x, want %08x", crc, want)
		}
		body := b[27+n : size]
		for _, s := range b[27 : 27+n] {
			cur = append(cur, body[:s]...)
			body = body[s:]
			if s < 255 {
				out = append(out, oggPacket{data: cur, granule: binary.LittleEndian.Uint64(b[6:]), flags: b[5]})
				cur = nil
			}
		}
		b = b[size:]
	}
	return out
}

// tone returns the audio packets of testdata/tone.opus, 2 s of 20 ms packets.
func tone(t *testing.T) [][]byte {
	t.Helper()
	var out [][]byte
	for _, p := range readOgg(t, "testdata/tone.opus")[2:] {
		out = append(out, p.data)
	}
	return out
}

// decodedSeconds decodes path with ffmpeg and returns its length.
func decodedSeconds(t *testing.T, path string) float64 {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "s16le", "-ac", "1", "-ar", "48000", "-").Output()
	if err != nil {
		t.Fatalf("ffmpeg cannot decode %s: %v", path, err)
	}
	return float64(len(out)/2) / 48000
}

func record(t *testing.T, write func(tr *Track)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.opus")
	tr, err := Create(path, time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC), "STOA_NAME=Ada")
	if err != nil {
		t.Fatal(err)
	}
	write(tr)
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func near(got, want float64) bool { return got > want-0.03 && got < want+0.03 }

func TestRecordingDecodesToTheSentLength(t *testing.T) {
	packets := tone(t)
	path := record(t, func(tr *Track) {
		for i, p := range packets {
			if err := tr.Write(uint16(1000+i), uint32(i*960), p); err != nil {
				t.Fatal(err)
			}
		}
	})
	want := float64(len(packets)) * 0.02
	if got := decodedSeconds(t, path); !near(got, want-float64(preSkip)/48000) {
		t.Errorf("decoded %.3f s, want %.3f s", got, want)
	}
	pkts := readOgg(t, path)
	if string(pkts[0].data[:8]) != "OpusHead" || pkts[0].flags != pageBOS {
		t.Errorf("first page = %q flags %d, want OpusHead with BOS", pkts[0].data[:8], pkts[0].flags)
	}
	if !bytes.Contains(pkts[1].data, []byte("STOA_NAME=Ada")) || !bytes.Contains(pkts[1].data, []byte("STOA_START=2026-12-12T09:00:00Z")) {
		t.Errorf("comment header %q lacks the name and start time", pkts[1].data)
	}
	if last := pkts[len(pkts)-1]; last.flags != pageEOS || last.granule != uint64(len(packets))*960 {
		t.Errorf("last page flags %d granule %d, want EOS at %d", last.flags, last.granule, len(packets)*960)
	}
}

// Lost packets and a stretch with no packets at all still take their time in the file,
// so it lines up with the meeting's clock.
func TestGapsKeepTheirLength(t *testing.T) {
	packets := tone(t)
	path := record(t, func(tr *Track) {
		for i, p := range packets {
			if i%10 == 3 {
				continue // lost
			}
			ts := uint32(i * 960)
			if i >= 50 {
				ts += 3 * 48000 // the sender went quiet for 3 s
			}
			_ = tr.Write(uint16(i), ts, p)
		}
	})
	want := float64(len(packets))*0.02 + 3
	if got := decodedSeconds(t, path); !near(got, want-float64(preSkip)/48000) {
		t.Errorf("decoded %.3f s, want %.3f s including the lost packets and the 3 s pause", got, want)
	}
}

func TestReorderedAndDuplicatePacketsAreWrittenOnceInOrder(t *testing.T) {
	packets := tone(t)[:20]
	order := []int{0, 2, 1, 3, 3, 5, 4, 6, 7, 9, 8, 10, 11, 12, 13, 15, 14, 16, 17, 19, 18, 0, 1}
	path := record(t, func(tr *Track) {
		for _, i := range order {
			_ = tr.Write(uint16(65530+i), uint32(i*960), packets[i])
		}
	})
	got := readOgg(t, path)[2:]
	got = got[:len(got)-1] // end-of-stream page
	if len(got) != len(packets) {
		t.Fatalf("wrote %d packets, want %d", len(got), len(packets))
	}
	for i, p := range got {
		if !bytes.Equal(p.data, packets[i]) || p.granule != uint64(i+1)*960 {
			t.Fatalf("packet %d is not the %d-th sent, or granule %d is not %d", i, i, p.granule, (i+1)*960)
		}
	}
}

func TestOpusGapCoversExactly(t *testing.T) {
	silk20 := []byte{1 << 3}    // SILK NB 20 ms, mono
	celt20 := []byte{31<<3 | 4} // CELT FB 20 ms, stereo
	for _, tt := range []struct {
		prev    []byte
		samples int
	}{
		{silk20, 960}, {silk20, 4560}, {silk20, 95 * 48}, {celt20, 48000 * 3}, {celt20, 120}, {silk20, 100},
	} {
		total := 0
		for _, p := range opusGap(tt.prev, tt.samples) {
			n, err := opusSamples(p)
			if err != nil {
				t.Fatalf("gap packet %x: %v", p, err)
			}
			if p[0]&4 != tt.prev[0]&4 {
				t.Errorf("gap packet %x changes the channel count of %x", p, tt.prev)
			}
			total += n
		}
		if want := tt.samples / 120 * 120; total != want {
			t.Errorf("gap of %d samples after %x covers %d, want %d", tt.samples, tt.prev, total, want)
		}
	}
}

func TestCreateRefusesToOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.opus")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, time.Now()); err == nil {
		t.Error("Create over an existing file = nil, want an error")
	}
}

func TestSinkWritesEverythingQueued(t *testing.T) {
	packets := tone(t)
	path := filepath.Join(t.TempDir(), "a.opus")
	tr, err := Create(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := NewSink(tr)
	for i, p := range packets {
		s.Write(uint16(i), uint32(i*960), p)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := len(readOgg(t, path)) - 3; got != len(packets) {
		t.Errorf("file holds %d audio packets, want the %d written", got, len(packets))
	}
}
