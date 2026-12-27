package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vkochetkov/corvoicer/server/internal/api/handlers"
	"github.com/vkochetkov/corvoicer/server/internal/config"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
	"github.com/vkochetkov/corvoicer/server/internal/repository/sqlite"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

type testBroadcast struct {
	service.LiveKitRoomService
	duringCreate func()
	fail         bool
	retired      []string
	checked      chan struct{}
}

func (*testBroadcast) RemoveParticipant(context.Context, string, string) error { return nil }
func (f *testBroadcast) CreateWHIPIngress(context.Context, string) (*lk.IngressResult, error) {
	if f.duringCreate != nil {
		f.duringCreate()
	}
	return &lk.IngressResult{IngressID: uuid.NewString(), StreamKey: uuid.NewString(), ParticipantIdentity: uuid.NewString()}, nil
}
func (f *testBroadcast) DeleteIngress(_ context.Context, id string) error {
	if f.fail {
		return errors.New("unavailable")
	}
	f.retired = append(f.retired, id)
	return nil
}

func TestDelegationUpgrade(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(t.TempDir() + "/room.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.RunMigrations(db, serverMigrations()[:7]); err != nil {
		t.Fatal(err)
	}
	rooms, people, streams := sqlite.NewRoomRepo(db), sqlite.NewParticipantRepo(db), sqlite.NewStreamRepo(db)
	id, owner, slot, ingress := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	room := domain.Room{RoomID: id, OwnerSessionID: owner, ActiveStreamSessionID: &slot, Mode: domain.ModeStream, Status: "open", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), InviteTokenHash: uuid.NewString()}
	if err := rooms.Create(ctx, &room); err != nil {
		t.Fatal(err)
	}
	if err := people.Create(ctx, &domain.ParticipantSession{ParticipantSessionID: owner, RoomID: id, Role: "owner", DisplayName: "Alex", JoinedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := streams.Create(ctx, &domain.StreamSession{StreamSessionID: slot, RoomID: id, ParticipantSessionID: owner, IngressID: &ingress, StartedAt: time.Now(), State: "starting"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := sqlite.RunMigrations(db, serverMigrations()); err != nil {
			t.Fatal(err)
		}
	}
	svc := service.NewStreamService(rooms, people, streams, &testBroadcast{}, "")
	view, err := svc.Delegation(ctx, id, service.DelegationCommand{Action: "sync", Session: owner})
	if err != nil || !view.CanBroadcast || view.State != "owner" || view.Version != 0 || view.OwnStream != slot {
		t.Fatal("lost existing slot on upgrade")
	}
	if err := svc.StopStream(ctx, id, owner, slot); err != nil {
		t.Fatal(err)
	}
}

func TestDelegation(t *testing.T) {
	for _, scenario := range []string{"rights", "revoke during setup", "retry", "leave owner", "leave delegate", "kick", "close", "finish", "owner finish", "owner finish retry"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			db, err := sqlite.Open(t.TempDir() + "/room.db")
			check(err)
			defer db.Close()
			check(sqlite.RunMigrations(db, serverMigrations()))
			rooms, people, streams := sqlite.NewRoomRepo(db), sqlite.NewParticipantRepo(db), sqlite.NewStreamRepo(db)
			id, owner, guest, viewer, external := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
			for room, host := range map[string]string{id: owner, uuid.NewString(): external} {
				check(rooms.Create(ctx, &domain.Room{RoomID: room, OwnerSessionID: host, Mode: domain.ModeCinema, Status: "open", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), InviteTokenHash: uuid.NewString()}))
				check(people.Create(ctx, &domain.ParticipantSession{ParticipantSessionID: host, RoomID: room, Role: "owner", DisplayName: "Alex", JoinedAt: time.Now()}))
			}
			for _, member := range []string{viewer, guest} {
				check(people.Create(ctx, &domain.ParticipantSession{ParticipantSessionID: member, RoomID: id, Role: "member", DisplayName: "Alex", JoinedAt: time.Now()}))
			}
			target, err := people.GetByID(ctx, guest)
			check(err)
			remote := &testBroadcast{}
			svc := service.NewStreamService(rooms, people, streams, remote, "")
			roomSvc := service.NewRoomService(rooms, people, streams, nil, remote, svc, time.Hour, 16)
			mux := http.NewServeMux()
			handlers.NewStreamHandler(svc).Register(mux)
			call := func(who, action string, v int64, want int) service.DelegationView {
				t.Helper()
				cmd := service.DelegationCommand{Session: who, Action: action, Version: &v}
				if action == "offer" {
					cmd.Target = target.PublicID
				}
				body, err := json.Marshal(cmd)
				check(err)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/rooms/"+id+"/stream/delegation", bytes.NewReader(body)))
				if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s got %d want %d", action, w.Code, want)
				}
				for _, secret := range []string{owner, guest, viewer, external, "whip_"} {
					if strings.Contains(w.Body.String(), secret) {
						t.Fatal("sensitive field in snapshot")
					}
				}
				var view service.DelegationView
				if want == 200 {
					check(json.Unmarshal(w.Body.Bytes(), &view))
				}
				return view
			}
			denied := func(who string, v *int64) {
				t.Helper()
				if result, err := svc.StartWithVersion(ctx, id, who, v); err == nil || result != nil {
					t.Fatal("unexpected credentials")
				}
			}
			if strings.HasPrefix(scenario, "owner finish") {
				start, err := svc.StartStream(ctx, id, owner)
				check(err)
				cinema := service.NewCinemaService(rooms, svc)
				view, err := cinema.Execute(ctx, id, service.CinemaCommand{Action: "sync", ParticipantSessionID: owner})
				check(err)
				remote.fail = scenario == "owner finish retry"
				finished, err := cinema.Execute(ctx, id, service.CinemaCommand{Action: "finish", Version: view.Version, ParticipantSessionID: owner})
				check(err)
				if finished.Phase != "ended" {
					t.Fatal("film not finished")
				}
				if remote.fail {
					denied(owner, nil)
					pending, err := streams.PendingStops(ctx)
					check(err)
					if len(pending) != 1 || pending[0] != start.StreamSessionID {
						t.Fatal("stop not durable")
					}
				} else if len(remote.retired) != 1 || remote.retired[0] != start.IngressID || call(owner, "sync", 0, 200).Occupied {
					t.Fatal("owner stream still running")
				}
				return
			}
			if scenario == "rights" {
				call(external, "sync", 0, 403)
				call(external, "offer", 0, 403)
				other, err := people.GetByID(ctx, external)
				check(err)
				for _, invalid := range []string{other.PublicID, guest, uuid.NewString()} {
					if _, err := svc.Delegation(ctx, id, service.DelegationCommand{Session: owner, Target: invalid, Action: "offer", Version: new(int64)}); !errors.Is(err, domain.ErrBroadcastAccess) {
						t.Fatal("invalid target accepted")
					}
				}
				call(viewer, "offer", 0, 403)
				call(owner, "offer", 0, 200)
				call(viewer, "accept", 1, 403)
				call(owner, "decline", 1, 403)
				call(external, "accept", 1, 403)
				denied(owner, nil)
				denied(guest, nil)
				call(guest, "decline", 1, 200)
				call(owner, "offer", 0, 409)
				start, err := svc.StartStream(ctx, id, owner)
				check(err)
				call(owner, "offer", 2, 409)
				check(svc.StopStream(ctx, id, owner, start.StreamSessionID))
				old := call(owner, "offer", 2, 200)
				call(owner, "revoke", old.Version, 200)
				call(guest, "accept", old.Version, 409)
			}
			v := call(owner, "sync", 0, 200).Version
			pending := call(owner, "offer", v, 200)
			if pending.CanBroadcast || pending.Target != target.PublicID {
				t.Fatal("bad offer")
			}
			accepted := call(guest, "accept", pending.Version, 200)
			if !accepted.Selected || !accepted.CanBroadcast {
				t.Fatal("missing rights")
			}
			v = accepted.Version
			if scenario == "revoke during setup" {
				remote.duringCreate = func() { call(owner, "revoke", v, 200) }
				denied(guest, &v)
				if len(remote.retired) != 1 || !call(owner, "sync", 0, 200).CanBroadcast {
					t.Fatal("abandoned claim")
				}
				return
			}
			type outcome struct {
				start *service.StartStreamResult
				err   error
			}
			ch := make(chan outcome, 2)
			for range 2 {
				go func() { res, err := svc.StartWithVersion(ctx, id, guest, &v); ch <- outcome{res, err} }()
			}
			a, b := <-ch, <-ch
			if a.err != nil {
				a, b = b, a
			}
			check(a.err)
			if !errors.Is(b.err, domain.ErrStreamSlotOccupied) || b.start != nil {
				t.Fatal("expected one winner")
			}
			start := a.start
			if call(owner, "sync", 0, 200).OwnStream != "" || call(viewer, "sync", 0, 200).CanBroadcast || call(guest, "sync", 0, 200).OwnStream != start.StreamSessionID {
				t.Fatal("wrong personal view")
			}
			switch scenario {
			case "rights":
				denied(owner, nil)
				denied(external, &v)
				denied(viewer, &v)
				call(guest, "revoke", v, 403)
				adminKeys, err := config.SingleAdminKey(uuid.NewString())
				check(err)
				handlers.NewRoomHandler(roomSvc, nil, adminKeys).Register(mux)
				data, err := json.Marshal(map[string]string{"owner_display_name": "Alex", "admin_token": guest})
				check(err)
				deniedCreation := httptest.NewRecorder()
				mux.ServeHTTP(deniedCreation, httptest.NewRequest(http.MethodPost, "/api/v1/rooms", bytes.NewReader(data)))
				if deniedCreation.Code != 403 {
					t.Fatal("broadcast assignment granted room creation")
				}
				observer, err := people.GetByID(ctx, viewer)
				check(err)
				if !errors.Is(svc.StopStream(ctx, id, owner, start.StreamSessionID), domain.ErrNotBroadcaster) ||
					!errors.Is(roomSvc.KickParticipant(ctx, id, guest, observer.PublicID), domain.ErrNotOwner) ||
					!errors.Is(roomSvc.MuteParticipant(ctx, id, guest, observer.PublicID, true), domain.ErrNotOwner) {
					t.Fatal("role escalation")
				}
				if _, err := roomSvc.CloseRoom(ctx, id, guest); !errors.Is(err, domain.ErrNotOwner) {
					t.Fatal("unexpected close")
				}
				restored, err := roomSvc.RejoinRoom(ctx, guest)
				check(err)
				if restored.ActiveStream == nil || restored.Role != "member" {
					t.Fatal("lost authority on reconnect")
				}
				check(svc.StopStream(ctx, id, guest, start.StreamSessionID))
				denied(guest, nil)
				if !call(guest, "sync", 0, 200).CanBroadcast {
					t.Fatal("normal stop revoked")
				}
				revoked := call(owner, "revoke", v, 200)
				offer := call(owner, "offer", revoked.Version, 200)
				next := call(guest, "accept", offer.Version, 200)
				denied(guest, &v)
				call(owner, "revoke", next.Version, 200)
			case "retry":
				remote.fail = true
				if call(owner, "revoke", v, 200).State != "revoking" {
					t.Fatal("slot released prematurely")
				}
				denied(guest, &v)
				denied(owner, nil)
				ids, err := streams.PendingStops(ctx)
				check(err)
				if len(ids) != 1 || ids[0] != start.StreamSessionID {
					t.Fatal("missing durable cleanup")
				}
				remote.fail = false
				retry, cancel := context.WithCancel(ctx)
				defer cancel()
				done := make(chan struct{})
				go func() { svc.RetryStops(retry, streams); close(done) }()
				for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
					if call(owner, "sync", 0, 200).CanBroadcast {
						break
					}
					time.Sleep(time.Millisecond * 5)
				}
				cancel()
				<-done
			case "leave owner":
				check(roomSvc.LeaveRoom(ctx, owner))
				call(owner, "sync", 0, 403)
			case "leave delegate":
				check(roomSvc.LeaveRoom(ctx, guest))
				// An acknowledged exit can lose its response. A retry should leave
				// the released slot alone instead of retiring the same ingress twice.
				check(roomSvc.LeaveRoom(ctx, guest))
				if len(remote.retired) != 1 {
					t.Fatal("duplicate exit repeated retirement")
				}
				call(guest, "sync", 0, 403)
			case "kick":
				check(roomSvc.KickParticipant(ctx, id, owner, target.PublicID))
				call(guest, "sync", 0, 403)
			case "close":
				_, err := roomSvc.CloseRoom(ctx, id, owner)
				check(err)
				call(guest, "sync", 0, 410)
			case "finish":
				cinema := service.NewCinemaService(rooms, svc)
				view, err := cinema.Execute(ctx, id, service.CinemaCommand{Action: "sync", ParticipantSessionID: owner})
				check(err)
				cmd := service.CinemaCommand{Action: "finish", Version: view.Version, ParticipantSessionID: guest}
				if _, err = cinema.Execute(ctx, id, cmd); !errors.Is(err, domain.ErrNotOwner) {
					t.Fatal("delegate finished film")
				}
				cmd.ParticipantSessionID = owner
				_, err = cinema.Execute(ctx, id, cmd)
				check(err)
			}
			denied(guest, &v)
			room, err := rooms.GetByID(ctx, id)
			check(err)
			if room.ActiveStreamSessionID != nil || room.DelegateSessionID != "" || room.BroadcastState != "owner" || len(remote.retired) == 0 || remote.retired[len(remote.retired)-1] != start.IngressID {
				t.Fatal("incomplete retirement")
			}
			if scenario != "close" && scenario != "leave owner" {
				next, err := svc.StartStream(ctx, id, owner)
				check(err)
				if next.WhipBearerToken == start.WhipBearerToken {
					t.Fatal("credential reuse")
				}
			}
		})
	}
}

func (f *testBroadcast) RetireRoomIngress(ctx context.Context, room string) error {
	if f.checked != nil {
		close(f.checked)
	}
	return f.DeleteIngress(ctx, room)
}

func TestInterruptedBroadcast(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		ctx := t.Context()
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		path := t.TempDir() + "/room.db"
		db, err := sqlite.Open(path)
		check(err)
		check(sqlite.RunMigrations(db, serverMigrations()))
		rooms := sqlite.NewRoomRepo(db)
		id, owner, slot := uuid.NewString(), uuid.NewString(), uuid.NewString()
		check(rooms.Create(ctx, &domain.Room{RoomID: id, OwnerSessionID: owner, Mode: domain.ModeStream, Status: "open", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), InviteTokenHash: uuid.NewString()}))
		check(sqlite.NewParticipantRepo(db).Create(ctx, &domain.ParticipantSession{ParticipantSessionID: owner, RoomID: id, Role: "owner", DisplayName: "A", JoinedAt: time.Now()}))
		check(rooms.ClaimActiveStream(ctx, id, slot, owner, 0))
		claim, err := sqlite.NewStreamRepo(db).GetByID(ctx, slot)
		check(err)
		if claim.State != "provisioning" {
			t.Fatal("claim not recorded")
		}
		if legacy {
			_, err = db.Exec("DELETE FROM stream_sessions WHERE stream_session_id=?", slot)
			check(err)
		}
		check(db.Close())
		db, err = sqlite.Open(path)
		check(err)
		defer db.Close()
		rooms = sqlite.NewRoomRepo(db)
		streams := sqlite.NewStreamRepo(db)
		check(streams.RecoverClaims(ctx))
		ids, err := streams.PendingStops(ctx)
		check(err)
		if len(ids) != 1 || ids[0] != slot {
			t.Fatal("missing recovery")
		}
		remote := &testBroadcast{fail: true, checked: make(chan struct{})}
		svc := service.NewStreamService(rooms, sqlite.NewParticipantRepo(db), streams, remote, "")
		run := func() {
			retry, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan struct{})
			go func() { svc.RetryStops(retry, streams); close(done) }()
			if remote.fail {
				select {
				case <-remote.checked:
				case <-time.After(2 * time.Second):
					t.Fatal("missing retirement attempt")
				}
			}
			for until := time.Now().Add(time.Second); time.Now().Before(until); {
				room, err := rooms.GetByID(ctx, id)
				check(err)
				if room.ActiveStreamSessionID == nil || remote.fail {
					break
				}
				time.Sleep(time.Millisecond)
			}
			cancel()
			<-done
		}
		run()
		if _, err := svc.StartStream(ctx, id, owner); !errors.Is(err, domain.ErrStreamSlotOccupied) {
			t.Fatal("unconfirmed slot reused")
		}
		remote.fail = false
		remote.checked = nil
		run()
		if len(remote.retired) != 1 || remote.retired[0] != id {
			t.Fatal("recovery skipped")
		}
		next, err := svc.StartStream(ctx, id, owner)
		check(err)
		check(rooms.ClearActiveStream(ctx, id, slot))
		check(svc.StopStream(ctx, id, owner, next.StreamSessionID))
		_, err = db.Exec("UPDATE rooms SET expires_at=? WHERE room_id=?", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), id)
		check(err)
		n, err := rooms.DeleteExpired(ctx)
		check(err)
		if n != 1 {
			t.Fatal("expired room retained")
		}
	}
}
