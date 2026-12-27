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

func TestChatUpgradeAndAccess(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/room.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	migrations := serverMigrations()
	check(sqlite.RunMigrations(db, migrations[:6]))
	rooms := sqlite.NewRoomRepo(db)
	people := sqlite.NewParticipantRepo(db)
	addRoom := func(owner string) string {
		id := uuid.NewString()
		check(rooms.Create(ctx, &domain.Room{RoomID: id, Mode: "stream", OwnerSessionID: owner, InviteTokenHash: uuid.NewString(), Status: "open", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}))
		return id
	}
	old := uuid.NewString()
	legacy := addRoom(old)
	_, err = db.Exec(`INSERT INTO participant_sessions(participant_session_id,room_id,display_name,role,joined_at) VALUES(?,?,'Alex','owner',?)`, old, legacy, time.Now().UTC().Format(time.RFC3339))
	check(err)
	_, err = db.Exec(`INSERT INTO chat_messages VALUES(?,?,?,?,?,?)`, uuid.NewString(), legacy, old, uuid.NewString(), "legacy", time.Now().UTC().Format(time.RFC3339))
	check(err)
	check(sqlite.RunMigrations(db, migrations))
	svc := service.NewMessageService(sqlite.NewMessageRepo(db), people, 5000)
	roomSvc := service.NewRoomService(rooms, people, nil, nil, nil, nil, time.Hour, 16)
	if _, err := roomSvc.RejoinRoom(ctx, old); err == nil {
		t.Fatal("old rejoin accepted")
	}
	var n int
	check(db.QueryRow(`SELECT count(*) FROM chat_messages m JOIN participant_sessions p USING(participant_session_id) JOIN rooms r ON r.room_id=m.room_id WHERE r.status='closed' AND p.public_id<>p.participant_session_id AND m.text='legacy' AND p.kicked=1 AND p.left_at IS NOT NULL`).Scan(&n))
	if n != 1 {
		t.Fatal("old attribution lost")
	}
	mux := http.NewServeMux()
	handlers.NewMessageHandler(svc).Register(mux)
	owner, member, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	room, outside := addRoom(owner), addRoom(other)
	add := func(id, r, role string) string {
		check(people.Create(ctx, &domain.ParticipantSession{ParticipantSessionID: id, Role: role, DisplayName: "Alex", RoomID: r, JoinedAt: time.Now()}))
		p, err := people.GetByID(ctx, id)
		check(err)
		if p.PublicID == id || p.PublicID == "" {
			t.Fatal("missing public identity")
		}
		return p.PublicID
	}
	a, b, x := add(owner, room, "owner"), add(member, room, "member"), add(other, outside, "owner")
	if a == b {
		t.Fatal("namesakes share identity")
	}
	if _, err := people.GetByPublicID(ctx, member); err == nil {
		t.Fatal("private moderation target accepted")
	}
	check(sqlite.RunMigrations(db, migrations))
	post := func(r string, c domain.ChatCommand, status int) domain.ChatPage {
		t.Helper()
		buf, err := json.Marshal(c)
		check(err)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/rooms/"+r+"/chat", bytes.NewReader(buf)))
		if w.Code != status {
			t.Fatalf("%s status %d want %d", c.Action, w.Code, status)
		}
		for _, key := range []string{owner, member, other, old} {
			if strings.Contains(w.Body.String(), key) {
				t.Fatal("credential in response")
			}
		}
		var page domain.ChatPage
		if status == 200 {
			check(json.Unmarshal(w.Body.Bytes(), &page))
		}
		return page
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/rooms/"+room+"/messages", nil))
	if w.Code != 410 {
		t.Fatal("legacy history accessible")
	}
	post(legacy, domain.ChatCommand{Action: "history", Session: old}, 403)
	m, err := svc.SendMessage(ctx, room, member, uuid.NewString(), "Кино ||secret||")
	check(err)
	reply, err := svc.SendWithReferences(ctx, room, owner, uuid.NewString(), "reply", m.MessageID, b)
	check(err)
	if _, err = svc.SendWithReferences(ctx, room, member, uuid.NewString(), "reply", "", x); err == nil {
		t.Fatal("foreign mention accepted")
	}
	if _, err = svc.SendWithReferences(ctx, outside, other, uuid.NewString(), "reply", m.MessageID, ""); err == nil {
		t.Fatal("foreign quote accepted")
	}
	on := true
	cmd := func(who, act string) domain.ChatCommand {
		return domain.ChatCommand{Session: who, Action: act, ID: m.MessageID, Text: "кино", Emoji: "👍", Enabled: &on}
	}
	for _, act := range []string{"history", "context", "search", "edit", "delete", "react", "pin", "sync"} {
		for _, who := range []string{"", a, b, other, old} {
			post(room, cmd(who, act), 403)
		}
	}
	post(room, cmd(owner, "edit"), 403)
	post(room, cmd(owner, "delete"), 403)
	post(room, cmd(member, "pin"), 403)
	if len(post(outside, cmd(other, "context"), 200).Messages) != 0 {
		t.Fatal("cross-room context")
	}
	for _, act := range []string{"react", "delete", "pin", "edit"} {
		post(outside, cmd(other, act), 403)
	}
	part := cmd(owner, "sync")
	part.Limit = 1
	first := post(room, part, 200)
	part.After = first.Revision
	second := post(room, part, 200)
	if !first.More || second.More || first.Messages[0].ID != m.MessageID || second.Messages[0].ID != reply.MessageID {
		t.Fatal("change cursor skipped row")
	}
	if len(post(outside, cmd(other, "search"), 200).Messages) != 0 {
		t.Fatal("cross-room search")
	}
	search := cmd(owner, "search")
	results := post(room, search, 200)
	if len(results.Messages) != 1 || results.Messages[0].Author != b || strings.Contains(results.Messages[0].Text, "secret") {
		t.Fatal("unsafe result")
	}
	search.Text = "secret"
	if len(post(room, search, 200).Messages) != 0 {
		t.Fatal("hidden match")
	}
	pin := cmd(owner, "pin")
	pin.ID = reply.MessageID
	post(room, pin, 200)
	replaced := post(room, cmd(owner, "pin"), 200)
	if replaced.Pin == nil || replaced.Pin.ID != m.MessageID {
		t.Fatal("pin replacement failed")
	}
	post(room, cmd(member, "react"), 200)
	reaction := post(room, cmd(member, "react"), 200).Messages[0].Reactions
	if len(reaction) != 1 || reaction[0].Count != 1 || !reaction[0].Mine {
		t.Fatal("duplicate reaction")
	}
	otherView := post(room, cmd(owner, "context"), 200)
	if otherView.Pin.Reactions[0].Mine {
		t.Fatal("wrong reaction owner")
	}
	on = false
	if len(post(room, cmd(member, "react"), 200).Messages[0].Reactions) != 0 {
		t.Fatal("reaction stayed")
	}
	post(room, cmd(member, "edit"), 200)
	page := post(room, cmd(owner, "context"), 200)
	if len(page.Messages) != 2 || page.Pin == nil || !page.Pin.Edited {
		t.Fatal("edit or context missing")
	}
	post(room, cmd(member, "delete"), 200)
	sync := cmd(owner, "sync")
	sync.After = page.Revision
	diff := post(room, sync, 200)
	if len(diff.Messages) != 1 || !diff.Messages[0].Deleted || diff.Messages[0].Text != "" || diff.Pin != nil {
		t.Fatal("stale pin or message")
	}
	for _, row := range post(room, cmd(owner, "history"), 200).Messages {
		if row.Quote != "" {
			t.Fatal("stale quote")
		}
	}
	if len(post(room, cmd(owner, "search"), 200).Messages) != 0 {
		t.Fatal("deleted match")
	}
	check(people.SetLeftAt(ctx, member))
	for _, act := range []string{"history", "edit", "delete", "search", "sync", "pin", "react", "context"} {
		post(room, cmd(member, act), 403)
	}
	_, err = db.Exec(`UPDATE rooms SET expires_at=? WHERE room_id=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), outside)
	check(err)
	post(outside, cmd(other, "history"), 403)
	check(rooms.SetStatus(ctx, room, "closed"))
	post(room, cmd(owner, "history"), 403)
}
