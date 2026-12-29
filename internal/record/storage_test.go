package record

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkTrackStorage measures the Ogg file alone. Each iteration writes an
// hour of synthetic 20 ms Opus packets directly to the writer to avoid queue drops.
func BenchmarkTrackStorage(b *testing.B) {
	const frames = 3600 * 50
	for _, tc := range []struct {
		name  string
		bytes int
		every int
	}{
		{"load-32kbps", 80, 1},
		{"mic-64kbps", 160, 1},
		{"screen-96kbps", 240, 1},
		{"silence-400ms", 1, 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "track.opus")
			var size int64
			for b.Loop() {
				tr, err := Create(path, time.Unix(0, 0))
				if err != nil {
					b.Fatal(err)
				}
				var seq uint16
				for i := range frames {
					// A final packet closes the last silent gap at the hour mark.
					if i%tc.every != 0 && i != frames-1 {
						continue
					}
					payload := make([]byte, tc.bytes)
					payload[0] = 0xfc
					if err := tr.Write(seq, uint32(i*960), payload); err != nil {
						b.Fatal(errors.Join(err, tr.Close()))
					}
					seq++
				}
				if err := tr.Close(); err != nil {
					b.Fatal(err)
				}
				if tr.granule != 3600*48000 {
					b.Fatalf("recorded %d samples, want one hour at 48 kHz", tr.granule)
				}
				info, err := os.Stat(path)
				if err != nil {
					b.Fatal(err)
				}
				size = info.Size()
				if err := os.Remove(path); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(size), "B/audio-hour")
			b.ReportMetric(float64(size)/3600, "B/audio-second")
		})
	}
}
