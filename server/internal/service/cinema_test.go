package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

type screening struct {
	room   domain.Room
	people []domain.ParticipantSession
	state  domain.CinemaSession
	now    time.Time
}

func (s *screening) UpdateCinema(_ context.Context, _ string, update repository.CinemaUpdate) error {
	return update(s.room, s.people, &s.state, false)
}
func movie(t *testing.T) (*screening, func(string, CinemaCommand, error) CinemaView) {
	t.Helper()
	now := time.Now().UTC()
	f := &screening{now: now, room: domain.Room{OwnerSessionID: "host-id", Status: "open", Mode: domain.ModeCinema, ExpiresAt: now.Add(time.Hour)}, people: []domain.ParticipantSession{
		{ParticipantSessionID: "host-id", Role: "owner", DisplayName: "Alex"},
		{ParticipantSessionID: "guest-id", Role: "member", DisplayName: "Alex"},
	}}
	svc := NewCinemaService(f, nil)
	svc.now = func() time.Time { return f.now }
	call := func(who string, cmd CinemaCommand, want error) CinemaView {
		t.Helper()
		cmd.ParticipantSessionID = who + "-id"
		if cmd.Action != "sync" && cmd.Version == 0 {
			cmd.Version = f.state.Version
		}
		v, err := svc.Execute(t.Context(), "room", cmd)
		if !errors.Is(err, want) {
			t.Fatalf("%s error %v, want %v", cmd.Action, err, want)
		}
		return v
	}
	call("host", CinemaCommand{Action: "sync"}, nil)
	return f, call
}

func TestCinemaClocksAndPresence(t *testing.T) {
	f, run := movie(t)
	sync := CinemaCommand{Action: "sync"}
	start := CinemaCommand{Action: "countdown"}
	v := run("host", CinemaCommand{Action: "collect", Value: "Film"}, nil)
	if v.People[0].Status != "ready" || v.People[1].Status != "" || v.People[0].Name == v.People[1].Name {
		t.Fatal("roster")
	}
	for _, s := range []string{"silent", "minute", "ready"} {
		run("guest", CinemaCommand{Action: "status", Value: s}, nil)
	}
	run("host", CinemaCommand{Action: "countdown", Version: v.Version}, domain.ErrCinemaVersion)
	f.people = append(f.people, domain.ParticipantSession{ParticipantSessionID: "new-id", Role: "member"})
	v = run("new", sync, nil)
	if v.People[2].Status != "" {
		t.Fatal("new guest is already ready")
	}
	run("host", start, domain.ErrCinemaPending)
	run("host", CinemaCommand{Action: "countdown", Confirm: true}, nil)
	v = run("host", CinemaCommand{Action: "cancel"}, nil)
	if v.Phase != "checking" || v.Deadline != nil {
		t.Fatal("cancel")
	}
	f.people = f.people[:2]
	run("host", sync, nil)
	v = run("host", start, nil)
	if v.Deadline.Sub(f.now) != 10*time.Second {
		t.Fatal("deadline")
	}
	f.now = f.now.Add(6 * time.Second)
	f.people = append(f.people, domain.ParticipantSession{ParticipantSessionID: "late-id", Role: "member"})
	if got := run("late", sync, nil); !v.Deadline.Equal(*got.Deadline) {
		t.Fatal("late join restarted clock")
	}
	f.now = f.now.Add(5 * time.Second)
	if got := run("guest", sync, nil); got.Phase != "watching" || got.Deadline != nil {
		t.Fatal("expired countdown replayed")
	}
	req := CinemaCommand{Action: "request"}
	v = run("guest", req, nil)
	if run("guest", req, nil).Version != v.Version {
		t.Fatal("duplicate request")
	}
	run("host", CinemaCommand{Action: "later"}, nil)
	if run("guest", req, nil).People[1].Request != "later" {
		t.Fatal("lost response")
	}
	run("guest", CinemaCommand{Action: "withdraw"}, nil)
	issue := CinemaCommand{Action: "issue", Value: "video"}
	v = run("guest", issue, nil)
	if run("guest", issue, nil).Version != v.Version || run("late", sync, nil).People[1].Issue != "" || run("host", sync, nil).People[1].Issue != "video" {
		t.Fatal("private reports")
	}
	run("host", CinemaCommand{Action: "break", Minutes: 6}, domain.ErrCinemaAction)
	v = run("host", CinemaCommand{Action: "break", Minutes: 5, Value: "tea"}, nil)
	f.now = f.now.Add(2 * time.Minute)
	run("guest", CinemaCommand{Action: "status", Value: "returned"}, nil)
	next := run("host", CinemaCommand{Action: "extend", Minutes: 10}, nil)
	if next.Deadline.Sub(*v.Deadline) != 10*time.Minute {
		t.Fatal("extension")
	}
	f.now = *next.Deadline
	v = run("guest", sync, nil)
	if v.Phase != "waiting" || v.Deadline != nil || v.People[1].Status != "returned" || v.Reason != "tea" {
		t.Fatal("break expiry")
	}
	f.now = f.now.Add(time.Minute)
	if run("guest", sync, nil).Phase != "waiting" {
		t.Fatal("resumed without owner")
	}
	run("host", CinemaCommand{Action: "extend", Minutes: 15}, nil)
	run("host", CinemaCommand{Action: "return"}, nil)
	run("host", CinemaCommand{Action: "countdown", Confirm: true}, nil)
	f.people = f.people[1:]
	v = run("guest", sync, nil)
	if v.Phase != "ended" || v.Deadline != nil {
		t.Fatal("owner exit")
	}
}

func TestCinemaPollVisibilityAndTie(t *testing.T) {
	_, run := movie(t)
	for _, options := range [][]string{{"one"}, {"A", " a "}, {"a", "b", "c", "d", "e", "f", "g"}} {
		run("host", CinemaCommand{Action: "poll", Value: "What?", Options: options}, domain.ErrCinemaAction)
	}
	poll := CinemaCommand{Action: "poll", Value: "Next?", Options: []string{"one", "two", "three"}}
	run("host", poll, nil)
	run("host", poll, domain.ErrCinemaPhase)
	run("guest", CinemaCommand{Action: "vote", Choice: 3}, nil)
	run("guest", CinemaCommand{Action: "vote", Choice: 1}, nil)
	run("host", CinemaCommand{Action: "vote", Choice: 2}, nil)
	v := run("guest", CinemaCommand{Action: "sync"}, nil)
	data, err := json.Marshal(v)
	if err != nil || strings.Contains(string(data), "-id") || strings.Contains(string(data), "totals") || v.Poll.Choice != 1 {
		t.Fatal("private data in projection or lost selection")
	}
	run("guest", CinemaCommand{Action: "close_poll"}, domain.ErrNotOwner)
	v = run("host", CinemaCommand{Action: "close_poll"}, nil)
	if !slices.Equal(v.Poll.Totals, []int{1, 1, 0}) || v.Poll.Winner != 0 {
		t.Fatal("tie or duplicate vote")
	}
	run("guest", CinemaCommand{Action: "vote", Choice: 1}, domain.ErrCinemaPhase)
	run("host", CinemaCommand{Action: "decide", Choice: 3}, domain.ErrCinemaPhase)
	run("guest", CinemaCommand{Action: "decide", Choice: 1}, domain.ErrNotOwner)
	run("host", CinemaCommand{Action: "decide", Choice: 2}, nil)
	run("host", poll, nil)
	run("guest", CinemaCommand{Action: "vote", Choice: 1}, nil)
	if run("host", CinemaCommand{Action: "close_poll"}, nil).Poll.Winner != 1 {
		t.Fatal("winner")
	}
}

func TestCinemaAuthorization(t *testing.T) {
	f, run := movie(t)
	for _, action := range []string{"collect", "countdown", "cancel", "later", "return", "finish", "close_poll"} {
		run("guest", CinemaCommand{Action: action}, domain.ErrNotOwner)
	}
	run("guest", CinemaCommand{Action: "break", Minutes: 5}, domain.ErrNotOwner)
	run("guest", CinemaCommand{Action: "poll", Value: "Q", Options: []string{"1", "2"}}, domain.ErrNotOwner)
	run("other", CinemaCommand{Action: "sync"}, domain.ErrCinemaAccess)
	f.room.Mode = domain.ModeStream
	run("host", CinemaCommand{Action: "collect"}, domain.ErrCinemaMode)
	f.room.Mode = domain.ModeCinema
	f.room.Status = "closed"
	run("guest", CinemaCommand{Action: "sync"}, domain.ErrRoomClosed)
	f.room.Status = "open"
	f.now = f.room.ExpiresAt
	run("host", CinemaCommand{Action: "collect"}, domain.ErrRoomExpired)
}
