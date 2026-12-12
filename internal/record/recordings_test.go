package record

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordingsListAndDelete(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return clock }
	packets := tone(t)
	for _, who := range []string{"Ada", "李华"} {
		s, err := r.Start("team", "m1", "mic", "microphone", "sub-"+who, who)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range packets[:10] {
			s.Write(uint16(i), uint32(i*960), p)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Second)
	}
	list, err := r.List("team")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Files) != 2 {
		t.Fatalf("recordings of team = %+v, want one meeting with two files", list)
	}
	first := list[0].Files[0]
	if first.Person != "Ada" || first.User != "sub-Ada" || first.Source != "microphone" || first.Size == 0 {
		t.Errorf("first file = %+v, want Ada's microphone with a size", first)
	}
	if !list[0].Start.Equal(time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("meeting start = %v, want the first file's start", list[0].Start)
	}
	path, ok := r.Path("team", "m1", first.Name)
	if !ok {
		t.Fatalf("Path of a listed file = not found")
	}
	if got := decodedSeconds(t, path); !near(got, 0.2-float64(preSkip)/48000) {
		t.Errorf("listed file decodes to %.3f s, want 0.2 s", got)
	}
	if ok, err := r.Delete("team", "m1"); !ok || err != nil {
		t.Errorf("Delete = %v %v, want true nil", ok, err)
	}
	if list, _ := r.List("team"); len(list) != 0 {
		t.Errorf("recordings after delete = %+v, want none", list)
	}
}

func TestRecordingNamesCannotLeaveTheDirectory(t *testing.T) {
	dir := t.TempDir()
	r, err := Open(filepath.Join(dir, "rec"))
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "secret.opus")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][3]string{{"..", "..", "secret.opus"}, {"team", "..", "secret.opus"}, {"team", "m1", "../../../secret.opus"}, {"team", "m1", "x.json"}} {
		if path, ok := r.Path(p[0], p[1], p[2]); ok {
			t.Errorf("Path(%q) = %s, want not found", p, path)
		}
	}
	if ok, _ := r.Delete("..", "rec"); ok {
		t.Error("Delete(.., rec) removed something outside its room")
	}
	if _, err := r.Start("../x", "m1", "mic", "microphone", "", "a"); err == nil {
		t.Error("Start with a room of ../x = nil, want an error")
	}
	if _, err := os.Stat(secret); err != nil {
		t.Errorf("file outside the recordings directory is gone: %v", err)
	}
}
