package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/m1ngsama/stoa/internal/auth"
	"github.com/m1ngsama/stoa/internal/store"
)

const origin = "https://meet.example"

type fixture struct {
	mux *http.ServeMux
	a   *auth.Auth
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	a, err := auth.New(auth.Config{Issuer: "https://id.example", Origin: origin, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "rooms.json"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Rooms{Auth: a, Store: s, Origin: origin, Now: time.Now}).Register(mux)
	return fixture{mux: mux, a: a}
}

// do sends a request as sub (or as a guest when sub is empty) from Stoa's own origin.
func (f fixture) do(method, path, sub, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	if sub != "" {
		r.AddCookie(f.a.SessionCookie(auth.Identity{Sub: sub, Name: "Name " + sub}))
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}

func TestCreateThenAnyoneLooksUp(t *testing.T) {
	f := newFixture(t)
	if w := f.do("POST", "/api/rooms", "u1", `{"name":"team","title":" 周会 "}`); w.Code != http.StatusCreated {
		t.Fatalf("create = %d %s, want 201", w.Code, w.Body)
	}
	w := f.do("GET", "/api/rooms/team", "", "")
	var got RoomInfo
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("guest lookup = %d %s", w.Code, w.Body)
	}
	if got != (RoomInfo{Name: "team", Title: "周会", OwnerName: "Name u1"}) {
		t.Errorf("guest lookup = %+v, want team, 周会, Name u1", got)
	}
	var fields map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["owner"]; ok {
		t.Errorf("guest lookup %s exposes the owner's subject", w.Body)
	}
	if w := f.do("GET", "/api/rooms/nope", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("lookup of a missing room = %d, want 404", w.Code)
	}
}

func TestCreateRefuses(t *testing.T) {
	f := newFixture(t)
	f.do("POST", "/api/rooms", "u1", `{"name":"team","title":"a"}`)
	tests := []struct {
		name, sub, body string
		want            int
	}{
		{"guest", "", `{"name":"x","title":"a"}`, http.StatusUnauthorized},
		{"taken name", "u2", `{"name":"team","title":"a"}`, http.StatusConflict},
		{"bad name", "u1", `{"name":"Team","title":"a"}`, http.StatusBadRequest},
		{"empty title", "u1", `{"name":"x","title":"  "}`, http.StatusBadRequest},
		{"long title", "u1", `{"name":"x","title":"` + strings.Repeat("字", 101) + `"}`, http.StatusBadRequest},
		{"bad JSON", "u1", `{`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		if w := f.do("POST", "/api/rooms", tt.sub, tt.body); w.Code != tt.want {
			t.Errorf("%s: create = %d %s, want %d", tt.name, w.Code, w.Body, tt.want)
		}
	}
}

func TestWritesNeedSameOrigin(t *testing.T) {
	f := newFixture(t)
	r := httptest.NewRequest("POST", "/api/rooms", strings.NewReader(`{"name":"x","title":"a"}`))
	r.Header.Set("Origin", "https://evil.example")
	r.AddCookie(f.a.SessionCookie(auth.Identity{Sub: "u1"}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-origin create = %d, want 403", w.Code)
	}
}

func TestListAndDeleteAreTheOwners(t *testing.T) {
	f := newFixture(t)
	f.do("POST", "/api/rooms", "u1", `{"name":"a","title":"A"}`)
	f.do("POST", "/api/rooms", "u2", `{"name":"b","title":"B"}`)
	var list []RoomInfo
	if err := json.Unmarshal(f.do("GET", "/api/rooms", "u1", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "a" {
		t.Errorf("u1's rooms = %+v, want only a", list)
	}
	if w := f.do("GET", "/api/rooms", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("guest list = %d, want 401", w.Code)
	}
	if w := f.do("DELETE", "/api/rooms/b", "u1", ""); w.Code != http.StatusNotFound {
		t.Errorf("u1 deleting u2's room = %d, want 404", w.Code)
	}
	if w := f.do("DELETE", "/api/rooms/a", "u1", ""); w.Code != http.StatusNoContent {
		t.Errorf("u1 deleting its room = %d, want 204", w.Code)
	}
	if w := f.do("GET", "/api/rooms/a", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("lookup after delete = %d, want 404", w.Code)
	}
}
