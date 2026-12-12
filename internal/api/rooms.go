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
	"github.com/m1ngsama/stoa/internal/record"
	"github.com/m1ngsama/stoa/internal/store"
)

const maxTitleLen = 100

// Rooms serves /api/rooms. Creating, listing, and deleting rooms need a signed-in person;
// looking one up by name does not, so guests can see what they are joining.
type Rooms struct {
	Auth       *auth.Auth
	Store      *store.Rooms
	Recordings *record.Recordings
	Origin     string
	Now        func() time.Time
}

// RoomInfo is what anyone may learn about a room. Anyone may know whether it records,
// because people decide whether to join knowing that.
type RoomInfo struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	OwnerName string `json:"ownerName"`
	Record    bool   `json:"record"`
	// Mine is true for the room's owner.
	Mine bool `json:"mine"`
}

func info(r store.Room, viewer string) RoomInfo {
	return RoomInfo{Name: r.Name, Title: r.Title, OwnerName: r.OwnerName, Record: r.Record, Mine: viewer != "" && viewer == r.Owner}
}

// Register adds the room endpoints to mux.
func (h *Rooms) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rooms", h.list)
	mux.HandleFunc("POST /api/rooms", h.create)
	mux.HandleFunc("GET /api/rooms/{name}", h.get)
	mux.HandleFunc("DELETE /api/rooms/{name}", h.delete)
	mux.HandleFunc("PUT /api/rooms/{name}/record", h.setRecord)
	mux.HandleFunc("GET /api/rooms/{name}/recordings", h.recordings)
	mux.HandleFunc("GET /api/rooms/{name}/recordings/{meeting}/{file}", h.download)
	mux.HandleFunc("DELETE /api/rooms/{name}/recordings/{meeting}", h.deleteRecording)
}

func (h *Rooms) get(w http.ResponseWriter, r *http.Request) {
	room, ok := h.Store.Get(r.PathValue("name"))
	if !ok {
		writeError(w, http.StatusNotFound, "没有这个会议室")
		return
	}
	id, _ := h.Auth.Session(r)
	writeJSON(w, http.StatusOK, info(room, id.Sub))
}

func (h *Rooms) list(w http.ResponseWriter, r *http.Request) {
	id, ok := h.Auth.Session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "请先登录")
		return
	}
	list := []RoomInfo{}
	for _, room := range h.Store.Owned(id.Sub) {
		list = append(list, info(room, id.Sub))
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *Rooms) create(w http.ResponseWriter, r *http.Request) {
	id, ok := h.signedInWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		Name   string `json:"name"`
		Title  string `json:"title"`
		Record bool   `json:"record"`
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
	room := store.Room{Name: body.Name, Title: body.Title, Owner: id.Sub, OwnerName: id.Name, Created: h.Now(), Record: body.Record}
	switch err := h.Store.Create(room); {
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "这个地址已经有人用了，换一个吧")
	case err != nil:
		slog.Error("create room", "room", room.Name, "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法创建会议室，请稍后再试")
	default:
		writeJSON(w, http.StatusCreated, info(room, id.Sub))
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
		// Recordings go with the room, so a new room of the same name starts empty.
		if err := h.Recordings.DeleteRoom(r.PathValue("name")); err != nil {
			slog.Error("delete recordings of a deleted room", "room", r.PathValue("name"), "err", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Rooms) setRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := h.signedInWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		Record bool `json:"record"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	switch changed, err := h.Store.SetRecord(r.PathValue("name"), id.Sub, body.Record); {
	case err != nil:
		slog.Error("set recording", "room", r.PathValue("name"), "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法修改录制设置，请稍后再试")
	case !changed:
		writeError(w, http.StatusNotFound, "没有这个会议室，或者它不是你创建的")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// owned returns the room named in the path if the signed-in person owns it, and
// answers the request otherwise. Recordings are the owner's alone.
func (h *Rooms) owned(w http.ResponseWriter, r *http.Request) (store.Room, bool) {
	id, ok := h.Auth.Session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "请先登录")
		return store.Room{}, false
	}
	room, ok := h.Store.Get(r.PathValue("name"))
	if !ok || room.Owner != id.Sub {
		writeError(w, http.StatusNotFound, "没有这个会议室，或者它不是你创建的")
		return store.Room{}, false
	}
	return room, true
}

func (h *Rooms) recordings(w http.ResponseWriter, r *http.Request) {
	room, ok := h.owned(w, r)
	if !ok {
		return
	}
	list, err := h.Recordings.List(room.Name)
	if err != nil {
		slog.Error("list recordings", "room", room.Name, "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法读取录音，请稍后再试")
		return
	}
	if list == nil {
		list = []record.Meeting{}
	}
	for i := range list {
		for j := range list[i].Files {
			list[i].Files[j].User = ""
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *Rooms) download(w http.ResponseWriter, r *http.Request) {
	room, ok := h.owned(w, r)
	if !ok {
		return
	}
	path, ok := h.Recordings.Path(room.Name, r.PathValue("meeting"), r.PathValue("file"))
	if !ok {
		writeError(w, http.StatusNotFound, "没有这个录音文件")
		return
	}
	w.Header().Set("Content-Type", "audio/ogg")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("file")+`"`)
	http.ServeFile(w, r, path)
}

func (h *Rooms) deleteRecording(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.signedInWrite(w, r); !ok {
		return
	}
	room, ok := h.owned(w, r)
	if !ok {
		return
	}
	switch deleted, err := h.Recordings.Delete(room.Name, r.PathValue("meeting")); {
	case err != nil:
		slog.Error("delete recording", "room", room.Name, "err", err)
		writeError(w, http.StatusInternalServerError, "暂时无法删除录音，请稍后再试")
	case !deleted:
		writeError(w, http.StatusNotFound, "没有这场会议的录音")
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
