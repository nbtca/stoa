package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbtca/stoa/internal/api"
	"github.com/nbtca/stoa/internal/auth"
	"github.com/nbtca/stoa/internal/record"
	"github.com/nbtca/stoa/internal/sfu"
	"github.com/nbtca/stoa/internal/store"
)

func TestSwitchIssuerKeepsRoomOwnersSeparate(t *testing.T) {
	const origin = "https://meet.example"
	cfg := auth.Config{Issuer: "https://auth.m1ng.space", Origin: origin, Key: make([]byte, 32)}
	legacy, err := auth.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Issuer = "https://auth.app.nbtca.space"
	cfg.NBTCAClientID = "client-id"
	nbtca, err := auth.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	person := auth.Identity{Sub: "same-sub", Name: "Ada"}
	oldSession := legacy.SessionCookie(person)
	newSession := nbtca.SessionCookie(person)
	dir := t.TempDir()
	rooms, err := store.Open(filepath.Join(dir, "rooms.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := rooms.Create(store.Room{Name: "old", Owner: person.Sub, OwnerName: person.Name, Record: true}); err != nil {
		t.Fatal(err)
	}
	rec, err := record.Open(filepath.Join(dir, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&api.Rooms{Auth: nbtca, Store: rooms, Recordings: rec, Origin: origin, Now: time.Now}).Register(mux)
	request := func(cookie *http.Cookie, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		return w.Body.Bytes()
	}
	join := func(a *auth.Auth, cookie *http.Cookie, room string) sfu.Admission {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/ws", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		access, err := admit(a, rooms)(r, room)
		if err != nil {
			t.Fatal(err)
		}
		return access
	}

	if got := join(legacy, oldSession, "old"); !got.Moderator {
		t.Fatalf("original owner lost moderation rights: %+v", got)
	}
	request(oldSession, "GET", "/api/rooms", "", http.StatusUnauthorized)
	if got := join(nbtca, oldSession, "old"); got != (sfu.Admission{Recording: true}) {
		t.Errorf("old session after switching issuers = %+v, want guest", got)
	}
	if got := join(nbtca, newSession, "old"); got.User == "" || got.User == person.Sub || got.Moderator {
		t.Errorf("NBTCA participant in old room = %+v, want a distinct signed-in non-owner", got)
	}
	var old api.RoomInfo
	if err := json.Unmarshal(request(newSession, "GET", "/api/rooms/old", "", http.StatusOK), &old); err != nil {
		t.Fatal(err)
	}
	if old.Mine {
		t.Error("NBTCA user inherited the old room")
	}
	request(newSession, "GET", "/api/rooms/old/recordings", "", http.StatusNotFound)
	request(newSession, "PUT", "/api/rooms/old/record", `{"record":false}`, http.StatusNotFound)
	request(newSession, "DELETE", "/api/rooms/old", "", http.StatusNotFound)

	request(newSession, "POST", "/api/rooms", `{"name":"new","title":"Weekly"}`, http.StatusCreated)
	request(newSession, "PUT", "/api/rooms/new/record", `{"record":true}`, http.StatusNoContent)
	request(newSession, "GET", "/api/rooms/new/recordings", "", http.StatusOK)
	var owned []api.RoomInfo
	if err := json.Unmarshal(request(newSession, "GET", "/api/rooms", "", http.StatusOK), &owned); err != nil {
		t.Fatal(err)
	}
	if len(owned) != 1 || owned[0].Name != "new" || !owned[0].Mine {
		t.Errorf("NBTCA user's rooms = %+v, want only the new room", owned)
	}
	if got := join(nbtca, newSession, "new"); !got.Moderator || !got.Recording || got.Name != person.Name {
		t.Errorf("NBTCA room owner = %+v, want Ada as moderator with recording on", got)
	}
	if got := join(nbtca, nil, "new"); got != (sfu.Admission{Recording: true}) {
		t.Errorf("guest admission = %+v, want only the recording notice", got)
	}
}
