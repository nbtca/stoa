// Package api serves the HTTP endpoints for creating and looking up rooms.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/m1ngsama/stoa/internal/auth"
	"github.com/m1ngsama/stoa/internal/store"
)

const maxTitleLen = 100

// Rooms serves /api/rooms. Creating, listing, and deleting rooms need a signed-in person;
// looking one up by name does not, so guests can see what they are joining.
type Rooms struct {
	Auth   *auth.Auth
	Store  *store.Rooms
	Origin string
	Now    func() time.Time
}

// RoomInfo is what anyone may learn about a room.
type RoomInfo struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	OwnerName string `json:"ownerName"`
}

func info(r store.Room) RoomInfo {
	return RoomInfo{Name: r.Name, Title: r.Title, OwnerName: r.OwnerName}
}

// Register adds the room endpoints to mux.
func (h *Rooms) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rooms", h.list)
	mux.HandleFunc("POST /api/rooms", h.create)
	mux.HandleFunc("GET /api/rooms/{name}", h.get)
	mux.HandleFunc("DELETE /api/rooms/{name}", h.delete)
}

func (h *Rooms) get(w http.ResponseWriter, r *http.Request) {
	room, ok := h.Store.Get(r.PathValue("name"))
	if !ok {
		writeError(w, http.StatusNotFound, "没有这个会议室")
		return
	}
	writeJSON(w, http.StatusOK, info(room))
}

func (h *Rooms) list(w http.ResponseWriter, r *http.Request) {
	id, ok := h.Auth.Session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "请先登录")
		return
	}
	list := []RoomInfo{}
	for _, room := range h.Store.Owned(id.Sub) {
		list = append(list, info(room))
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *Rooms) create(w http.ResponseWriter, r *http.Request) {
	id, ok := h.signedInWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	if !store.NamePattern.MatchString(body.Name) {
		writeError(w, http.StatusBadRequest, "会议室地址只能包含小写字母、数字和连字符，最长 63 个字符")
		return
	}
	if body.Title == "" || utf8.RuneCountInString(body.Title) > maxTitleLen {
		writeError(w, http.StatusBadRequest, "会议名称需要 1 到 100 个字")
		return
	}
	room := store.Room{Name: body.Name, Title: body.Title, Owner: id.Sub, OwnerName: id.Name, Created: h.Now()}
	switch err := h.Store.Create(room); {
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "这个地址已经有人用了，换一个吧")
	case err != nil:
		slog.Error("create room", "room", room.Name, "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法创建会议室，请稍后再试")
	default:
		writeJSON(w, http.StatusCreated, info(room))
	}
}

func (h *Rooms) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := h.signedInWrite(w, r)
	if !ok {
		return
	}
	switch deleted, err := h.Store.Delete(r.PathValue("name"), id.Sub); {
	case err != nil:
		slog.Error("delete room", "room", r.PathValue("name"), "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法删除会议室，请稍后再试")
	case !deleted:
		writeError(w, http.StatusNotFound, "没有这个会议室，或者它不是你创建的")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// signedInWrite checks that a state-changing request comes from Stoa's own pages and a
// signed-in person. The session cookie is SameSite=Lax, which still lets other sites
// send it on some requests, so the Origin header is checked as well.
func (h *Rooms) signedInWrite(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	if r.Header.Get("Origin") != h.Origin {
		writeError(w, http.StatusForbidden, "请求来源不对")
		return auth.Identity{}, false
	}
	id, ok := h.Auth.Session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "请先登录")
	}
	return id, ok
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
