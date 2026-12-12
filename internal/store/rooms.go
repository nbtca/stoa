// Package store keeps the rooms people have created in a JSON file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Room is a meeting room someone created in advance. Its owner moderates it.
type Room struct {
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Owner     string    `json:"owner"`
	OwnerName string    `json:"ownerName"`
	Created   time.Time `json:"created"`
	// Record makes every meeting in the room record its audio.
	Record bool `json:"record,omitempty"`
}

// NamePattern is what a room name may look like: it appears in URLs as /r/<name>.
var NamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ErrExists means a room with that name already exists.
var ErrExists = errors.New("a room with that name already exists")

// Rooms is the set of created rooms, saved to one file after every change.
type Rooms struct {
	path string

	mu    sync.Mutex
	rooms map[string]Room
}

// Open loads the rooms saved at path. A missing file means no rooms yet.
func Open(path string) (*Rooms, error) {
	s := &Rooms{path: path, rooms: make(map[string]Room)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Room
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	for _, r := range list {
		s.rooms[r.Name] = r
	}
	return s, nil
}

// Get returns the room with that name.
func (s *Rooms) Get(name string) (Room, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[name]
	return r, ok
}

// Owned returns the rooms owner created, newest first.
func (s *Rooms) Owned(owner string) []Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []Room
	for _, r := range s.rooms {
		if r.Owner == owner {
			list = append(list, r)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
	return list
}

// Create adds r and saves the file. It fails with ErrExists if the name is taken.
func (s *Rooms) Create(r Room) error {
	if !NamePattern.MatchString(r.Name) {
		return fmt.Errorf("room name %q must be 1 to 63 lowercase letters, digits, or hyphens", r.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rooms[r.Name]; ok {
		return ErrExists
	}
	s.rooms[r.Name] = r
	if err := s.save(); err != nil {
		delete(s.rooms, r.Name)
		return err
	}
	return nil
}

// SetRecord turns recording on or off for the room named name if owner created it, and
// reports whether it did.
func (s *Rooms) SetRecord(name, owner string, record bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[name]
	if !ok || r.Owner != owner {
		return false, nil
	}
	old := r
	r.Record = record
	s.rooms[name] = r
	if err := s.save(); err != nil {
		s.rooms[name] = old
		return false, err
	}
	return true, nil
}

// Delete removes the room named name if owner created it, and reports whether it did.
func (s *Rooms) Delete(name, owner string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[name]
	if !ok || r.Owner != owner {
		return false, nil
	}
	delete(s.rooms, name)
	if err := s.save(); err != nil {
		s.rooms[name] = r
		return false, err
	}
	return true, nil
}

// save writes every room to a temporary file and renames it over the old one, so a
// crash leaves either the old or the new file, never a partial one.
func (s *Rooms) save() error {
	list := make([]Room, 0, len(s.rooms))
	for _, r := range s.rooms {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".rooms-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}
