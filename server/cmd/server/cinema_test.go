package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vkochetkov/corvoicer/server/internal/api/handlers"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository/sqlite"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

// Exercise the HTTP boundary and actual transaction, including an upgrade
// from a populated database and host leave/rejoin between two snapshots.
func TestCinemaAPI(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/room.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrations := serverMigrations()
	if err := sqlite.RunMigrations(db, migrations[:7]); err != nil {
		t.Fatal(err)
	}
	rooms := sqlite.NewRoomRepo(db)
	participants := sqlite.NewParticipantRepo(db)
	roomID, owner, guest := uuid.NewString(), uuid.NewString(), uuid.NewString()
	other, outside := uuid.NewString(), uuid.NewString()
	ctx := t.Context()
	add := func(id, room, role string) {
		t.Helper()
		err := participants.Create(ctx, &domain.ParticipantSession{ParticipantSessionID: id, RoomID: room, Role: role, DisplayName: "Alex", JoinedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []domain.Room{{RoomID: roomID, OwnerSessionID: owner, Mode: domain.ModeCinema}, {RoomID: other, OwnerSessionID: outside, Mode: domain.ModeStream}} {
		r.Status = "open"
		r.CreatedAt = time.Now()
		r.ExpiresAt = r.CreatedAt.Add(time.Hour)
		r.InviteTokenHash = uuid.NewString()
		if err := rooms.Create(ctx, &r); err != nil {
			t.Fatal(err)
		}
		add(r.OwnerSessionID, r.RoomID, "owner")
	}
	add(guest, roomID, "member")
	if err := sqlite.RunMigrations(db, migrations); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/cinema", handlers.Cinema(service.NewCinemaService(rooms, nil)))
	post := func(id string, b []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/rooms/"+id+"/cinema", bytes.NewReader(b))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	call := func(room, who, action string, version int64, want int) service.CinemaView {
		t.Helper()
		b, err := json.Marshal(service.CinemaCommand{Action: action, Version: version, ParticipantSessionID: who})
		if err != nil {
			t.Fatal(err)
		}
		w := post(room, b)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got %d, want %d", action, w.Code, want)
		}
		if strings.Contains(w.Body.String(), owner) || strings.Contains(w.Body.String(), guest) {
			t.Fatal("session disclosed")
		}
		var v service.CinemaView
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
		}
		return v
	}
	if post(roomID, []byte(`{"action":"sync","extra":1}`)).Code != 400 {
		t.Fatal("unknown field")
	}
	if post(roomID, []byte(`{"value":"`+strings.Repeat("x", 70000)+`"}`)).Code != 413 {
		t.Fatal("body limit")
	}
	call(roomID, "", "sync", 0, 400)
	call(other, outside, "collect", 1, 409)
	call(roomID, outside, "sync", 0, 403)
	call(roomID, outside, "collect", 1, 403)
	v := call(roomID, guest, "sync", 0, 200)
	call(roomID, guest, "collect", v.Version, 403)
	call(roomID, owner, "collect", v.Version, 200)
	call(roomID, owner, "collect", v.Version, 409)
	if err := participants.SetLeftAt(ctx, guest); err != nil {
		t.Fatal(err)
	}
	call(roomID, guest, "sync", 0, 403)
	call(roomID, guest, "request", 1, 403)
	kicked := uuid.NewString()
	add(kicked, roomID, "member")
	if err := participants.Kick(ctx, kicked); err != nil {
		t.Fatal(err)
	}
	call(roomID, kicked, "sync", 0, 403)
	v = call(roomID, owner, "sync", 0, 200)
	if len(v.People) != 1 {
		t.Fatal("inactive participants included")
	}
	v = call(roomID, owner, "countdown", v.Version, 200)
	if v.Deadline == nil {
		t.Fatal("no countdown")
	}
	if err := participants.SetLeftAt(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := participants.ClearLeftAtIfCapacity(ctx, owner, 16); err != nil {
		t.Fatal(err)
	}
	v = call(roomID, owner, "sync", 0, 200)
	if v.Phase != "ended" || v.Deadline != nil {
		t.Fatal("replayed host countdown")
	}
	// Only one concurrent writer with this revision can win.
	payload, _ := json.Marshal(service.CinemaCommand{ParticipantSessionID: owner, Action: "collect", Version: v.Version})
	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- post(roomID, payload).Code }()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("concurrent writers: %d %d", a, b)
	}
	if err := rooms.SetStatus(ctx, roomID, "closed"); err != nil {
		t.Fatal(err)
	}
	call(roomID, owner, "sync", 0, 410)
}
