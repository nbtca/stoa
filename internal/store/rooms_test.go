package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRoomsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rooms.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	if err := s.Create(Room{Name: "team", Title: "周会", Owner: "u1", OwnerName: "Ada", Created: created}); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := s.Get("team")
	if !ok || r.Owner != "u1" || r.Title != "周会" || !r.Created.Equal(created) {
		t.Errorf("after reopen, team = %+v %v, want the created room", r, ok)
	}
}

func TestCreateRefusesTakenAndInvalidNames(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "rooms.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(Room{Name: "team", Owner: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Create(Room{Name: "team", Owner: "u2"}); !errors.Is(err, ErrExists) {
		t.Errorf("second create of team = %v, want ErrExists", err)
	}
	if r, _ := s.Get("team"); r.Owner != "u1" {
		t.Errorf("team owner = %q after a refused create, want u1", r.Owner)
	}
	for _, name := range []string{"", "Team", "-a", "a/b", "../x"} {
		if err := s.Create(Room{Name: name, Owner: "u1"}); err == nil {
			t.Errorf("create %q = nil, want an error", name)
		}
	}
}

func TestOnlyTheOwnerDeletes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rooms.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(Room{Name: "team", Owner: "u1"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Delete("team", "u2"); ok || err != nil {
		t.Errorf("delete by another person = %v %v, want false nil", ok, err)
	}
	if ok, err := s.Delete("team", "u1"); !ok || err != nil {
		t.Errorf("delete by the owner = %v %v, want true nil", ok, err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("team"); ok {
		t.Error("deleted room came back after reopen")
	}
}

func TestOwnedIsNewestFirst(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "rooms.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, name := range []string{"a", "b", "c"} {
		if err := s.Create(Room{Name: name, Owner: "u1", Created: base.Add(time.Duration(i) * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Create(Room{Name: "x", Owner: "u2"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range s.Owned("u1") {
		got = append(got, r.Name)
	}
	if len(got) != 3 || got[0] != "c" || got[2] != "a" {
		t.Errorf("rooms owned by u1 = %v, want [c b a]", got)
	}
}

func TestFailedSaveKeepsMemoryAndFileInStep(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "rooms.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := s.Create(Room{Name: "team", Owner: "u1"}); err == nil {
		t.Fatal("create in a read-only directory = nil, want an error")
	}
	if _, ok := s.Get("team"); ok {
		t.Error("room exists in memory although saving it failed")
	}
}

func TestOnlyTheOwnerSetsRecording(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rooms.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(Room{Name: "team", Owner: "u1"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetRecord("team", "u2", true); ok || err != nil {
		t.Errorf("set by another person = %v %v, want false nil", ok, err)
	}
	if ok, err := s.SetRecord("team", "u1", true); !ok || err != nil {
		t.Errorf("set by the owner = %v %v, want true nil", ok, err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Get("team"); !r.Record {
		t.Error("recording setting was not saved")
	}
}
