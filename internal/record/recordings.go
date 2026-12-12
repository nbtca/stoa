package record

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Recordings keeps recorded meetings under dir as <room>/<meeting>/, one Ogg/Opus file
// per track plus meta.json describing them.
type Recordings struct {
	dir string
	now func() time.Time
}

// File is one recorded track.
type File struct {
	Name   string    `json:"name"`
	User   string    `json:"user,omitempty"`
	Person string    `json:"person"`
	Source string    `json:"source"`
	Start  time.Time `json:"start"`
	Size   int64     `json:"size"`
}

// Meeting is one recorded meeting with its files.
type Meeting struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
	Files []File    `json:"files"`
}

// idPattern is what room, meeting, and file names in paths may look like, so names
// taken from requests cannot leave dir.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

func valid(names ...string) bool {
	for _, n := range names {
		if !idPattern.MatchString(n) || strings.Contains(n, "..") {
			return false
		}
	}
	return true
}

// Open keeps recordings under dir, creating it if needed.
func Open(dir string) (*Recordings, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Recordings{dir: dir, now: time.Now}, nil
}

// Start creates the file for one track and returns a Sink that writes it.
func (r *Recordings) Start(room, meeting, track, source, user, person string) (*Sink, error) {
	if !valid(room, meeting) {
		return nil, fmt.Errorf("room %q or meeting %q is not a safe file name", room, meeting)
	}
	dir := filepath.Join(r.dir, room, meeting)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	start := r.now()
	f := File{
		Name:   fmt.Sprintf("%s-%s.opus", start.UTC().Format("150405.000"), randomName()),
		User:   user,
		Person: person,
		Source: source,
		Start:  start,
	}
	t, err := Create(filepath.Join(dir, f.Name), start,
		"STOA_ROOM="+room, "STOA_MEETING="+meeting, "STOA_TRACK="+track,
		"STOA_SOURCE="+source, "STOA_USER="+user, "STOA_NAME="+person, "TITLE="+person)
	if err != nil {
		return nil, err
	}
	// The sidecar is written before any audio, so a crash still leaves the file attributed.
	if err := writeJSON(filepath.Join(dir, f.Name+".json"), f); err != nil {
		_ = t.Close()
		return nil, err
	}
	return NewSink(t), nil
}

func randomName() string {
	return strings.ToLower(rand.Text()[:8])
}

// List returns the recorded meetings of room, newest first.
func (r *Recordings) List(room string) ([]Meeting, error) {
	if !valid(room) {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.Join(r.dir, room))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Meeting
	for _, e := range entries {
		if !e.IsDir() || !valid(e.Name()) {
			continue
		}
		m, err := r.meeting(room, e.Name())
		if err != nil {
			return nil, err
		}
		if len(m.Files) > 0 {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	return out, nil
}

func (r *Recordings) meeting(room, id string) (Meeting, error) {
	dir := filepath.Join(r.dir, room, id)
	sidecars, err := filepath.Glob(filepath.Join(dir, "*.opus.json"))
	if err != nil {
		return Meeting{}, err
	}
	m := Meeting{ID: id}
	for _, path := range sidecars {
		var f File
		data, err := os.ReadFile(path)
		if err != nil {
			return Meeting{}, err
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return Meeting{}, fmt.Errorf("read %s: %w", path, err)
		}
		info, err := os.Stat(filepath.Join(dir, f.Name))
		if err != nil {
			continue
		}
		f.Size = info.Size()
		m.Files = append(m.Files, f)
		if m.Start.IsZero() || f.Start.Before(m.Start) {
			m.Start = f.Start
		}
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Start.Before(m.Files[j].Start) })
	return m, nil
}

// Path returns the path of one recorded file, or false if it does not exist.
func (r *Recordings) Path(room, meeting, file string) (string, bool) {
	if !valid(room, meeting, file) || !strings.HasSuffix(file, ".opus") {
		return "", false
	}
	path := filepath.Join(r.dir, room, meeting, file)
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

// Delete removes one recorded meeting, and reports whether it existed.
func (r *Recordings) Delete(room, meeting string) (bool, error) {
	if !valid(room, meeting) {
		return false, nil
	}
	dir := filepath.Join(r.dir, room, meeting)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return true, os.RemoveAll(dir)
}

// DeleteRoom removes every recording of room.
func (r *Recordings) DeleteRoom(room string) error {
	if !valid(room) {
		return nil
	}
	return os.RemoveAll(filepath.Join(r.dir, room))
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
