package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

const testRoomTTL = 24 * time.Hour
const testMaxParticipants = 16

func newRoomServiceForTest(rooms *stubRoomRepo, participants *stubParticipantRepo, streams *stubStreamRepo, lk *stubLiveKit, ingress *stubIngress) *RoomService {
	return NewRoomService(
		rooms,
		participants,
		streams,
		NewInviteService(testInviteSecret),
		lk,
		ingress,
		testRoomTTL,
		testMaxParticipants,
	)
}

func TestCreateRoomInitialState(t *testing.T) {
	rooms := &stubRoomRepo{}
	participants := &stubParticipantRepo{}
	invites := NewInviteService(testInviteSecret)
	svc := NewRoomService(rooms, participants, &stubStreamRepo{}, invites, &stubLiveKit{}, &stubIngress{}, testRoomTTL, testMaxParticipants)

	res, err := svc.CreateRoom(context.Background(), "Alice")
	if err != nil {
		t.Fatalf("CreateRoom returned error: %v", err)
	}

	room, ok := rooms.rooms[res.RoomID]
	if !ok {
		t.Fatal("room was not persisted")
	}
	if room.Status != "open" {
		t.Errorf("status = %q, want %q", room.Status, "open")
	}
	if room.ActiveStreamSessionID != nil {
		t.Error("a new room must have no active stream")
	}
	if got := room.ExpiresAt.Sub(room.CreatedAt); got != testRoomTTL {
		t.Errorf("expires_at - created_at = %v, want %v", got, testRoomTTL)
	}
	if room.OwnerSessionID != res.OwnerSessionID {
		t.Errorf("owner_session_id = %q, want %q", room.OwnerSessionID, res.OwnerSessionID)
	}
	if room.InviteTokenHash != invites.HashToken(res.InviteToken) {
		t.Error("stored invite_token_hash must be the hash of the returned invite token")
	}
	if gotRoomID, err := invites.ValidateToken(res.InviteToken); err != nil || gotRoomID != res.RoomID {
		t.Errorf("invite token does not validate to the new room: room=%q err=%v", gotRoomID, err)
	}

	owner, ok := participants.byID[res.OwnerSessionID]
	if !ok {
		t.Fatal("owner participant session was not created")
	}
	if owner.Role != "owner" {
		t.Errorf("owner role = %q, want %q", owner.Role, "owner")
	}
	if owner.DisplayName != "Alice" {
		t.Errorf("owner display name = %q, want %q", owner.DisplayName, "Alice")
	}
	if owner.LeftAt != nil {
		t.Error("owner must start active (left_at = nil)")
	}
}

func validRoomForJoin() *domain.Room {
	return &domain.Room{
		RoomID:         "room-a",
		Status:         "open",
		OwnerSessionID: "owner-1",
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      time.Now().UTC().Add(time.Hour),
	}
}

func joinTokenFor(room *domain.Room) string {
	return NewInviteService(testInviteSecret).GenerateToken(room.RoomID, room.ExpiresAt)
}

func joinTokenExpiring(roomID string, expiresAt time.Time) string {
	return NewInviteService(testInviteSecret).GenerateToken(roomID, expiresAt)
}

func TestJoinRoomRejectsClosedRoom(t *testing.T) {
	room := validRoomForJoin()
	room.Status = "closed"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.JoinRoom(context.Background(), joinTokenFor(room), "Bob"); !errors.Is(err, domain.ErrRoomClosed) {
		t.Fatalf("expected ErrRoomClosed, got %v", err)
	}
}

func TestJoinRoomRejectsExpiredRoom(t *testing.T) {
	room := validRoomForJoin()
	room.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	// Token is still valid; the room itself is past its expiry.
	token := joinTokenExpiring(room.RoomID, time.Now().UTC().Add(time.Hour))
	if _, err := svc.JoinRoom(context.Background(), token, "Bob"); !errors.Is(err, domain.ErrRoomExpired) {
		t.Fatalf("expected ErrRoomExpired, got %v", err)
	}
}

func TestJoinRoomRejectsFullRoom(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}, activeCount: testMaxParticipants}
	svc := newRoomServiceForTest(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.JoinRoom(context.Background(), joinTokenFor(room), "Bob"); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("expected ErrRoomFull at %d active participants, got %v", testMaxParticipants, err)
	}
}

func TestJoinRoomRejectsInvalidToken(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.JoinRoom(context.Background(), "garbage", "Bob"); !errors.Is(err, domain.ErrInvalidInviteToken) {
		t.Fatalf("expected ErrInvalidInviteToken, got %v", err)
	}
}

func TestRejoinRoomRejectsClosedAndExpired(t *testing.T) {
	room := validRoomForJoin()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p1": {ParticipantSessionID: "p1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	room.Status = "closed"
	if _, err := svc.RejoinRoom(context.Background(), "p1"); !errors.Is(err, domain.ErrRoomClosed) {
		t.Fatalf("closed room: expected ErrRoomClosed, got %v", err)
	}

	room.Status = "open"
	room.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	if _, err := svc.RejoinRoom(context.Background(), "p1"); !errors.Is(err, domain.ErrRoomExpired) {
		t.Fatalf("expired room: expected ErrRoomExpired, got %v", err)
	}
}

func moderationFixture() (*stubRoomRepo, *stubParticipantRepo, *stubLiveKit, *RoomService) {
	room := validRoomForJoin()
	room.OwnerSessionID = "owner-1"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1":  {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
		"member-1": {ParticipantSessionID: "member-1", RoomID: room.RoomID, DisplayName: "Bob", Role: "member"},
		"other-1":  {ParticipantSessionID: "other-1", RoomID: "room-b", DisplayName: "Eve", Role: "member"},
	}}
	lk := &stubLiveKit{}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, lk, &stubIngress{})
	return rooms, participants, lk, svc
}

func TestMuteRequiresOwner(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	err := svc.MuteParticipant(context.Background(), "room-a", "member-1", "owner-1", true)
	if !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("a non-owner request must not reach LiveKit")
	}
}

func TestMuteRejectsSelf(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "owner-1", true); err == nil {
		t.Fatal("expected the owner self-mute to be rejected")
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("a self-mute must not reach LiveKit")
	}
}

func TestMuteRejectsTargetInOtherRoom(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "other-1", true); err == nil {
		t.Fatal("expected a target in another room to be rejected")
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("a cross-room mute must not reach LiveKit")
	}
}

func TestMuteRejectsInactiveTarget(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	left := time.Now().UTC()
	participants.byID["member-1"].LeftAt = &left

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "member-1", true); err == nil {
		t.Fatal("expected an inactive target to be rejected")
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("an inactive target must not reach LiveKit")
	}
}

func TestMuteIsIdempotent(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	participants.byID["member-1"].MutedByOwner = true

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "member-1", true); err != nil {
		t.Fatalf("unexpected error on idempotent mute: %v", err)
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("an idempotent mute must not call LiveKit")
	}
}

func TestMuteMirrorsMetadata(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "member-1", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lk.muteCalls) != 1 {
		t.Fatalf("expected one LiveKit mute call, got %d", len(lk.muteCalls))
	}
	if len(lk.metadata) != 1 || !strings.Contains(lk.metadata[0], `"muted_by_owner":true`) {
		t.Fatalf("expected metadata {\"muted_by_owner\":true}, got %v", lk.metadata)
	}
}

func TestMuteRollsBackOnLiveKitFailure(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	lk.muteErr = errors.New("livekit down")

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "member-1", true); err == nil {
		t.Fatal("expected an error when the LiveKit mute fails")
	}
	if got := participants.mutedSetOrder; len(got) != 2 || got[0] != true || got[1] != false {
		t.Fatalf("expected DB write then rollback [true false], got %v", got)
	}
	if participants.byID["member-1"].MutedByOwner {
		t.Fatal("muted_by_owner must be rolled back to its previous value")
	}
}

func TestLeaveByBroadcasterEndsStreamAndClearsSlot(t *testing.T) {
	room := validRoomForJoin()
	room.OwnerSessionID = "owner-1"
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
	}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               room.RoomID,
			ParticipantSessionID: "owner-1",
			State:                "starting",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ingress := &stubIngress{}
	svc := newRoomServiceForTest(rooms, participants, streams, &stubLiveKit{}, ingress)

	if err := svc.LeaveRoom(context.Background(), "owner-1"); err != nil {
		t.Fatalf("LeaveRoom returned error: %v", err)
	}
	if len(participants.leftCalls) != 1 || participants.leftCalls[0] != "owner-1" {
		t.Fatalf("expected left_at to be set for owner-1, got %v", participants.leftCalls)
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-1" {
		t.Fatalf("expected ingress ing-1 to be deleted, got %v", ingress.deleted)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 to be ended, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatal("expected the stream slot to be cleared")
	}
}
