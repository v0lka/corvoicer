package service

import (
	"context"
	"errors"
	"fmt"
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
		// The real StreamService is the StreamEnder: RoomService delegates the
		// whole termination sequence to it.
		NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, ""),
		testRoomTTL,
		testMaxParticipants,
	)
}

func TestCreateRoomInitialState(t *testing.T) {
	rooms := &stubRoomRepo{}
	participants := &stubParticipantRepo{}
	streams := &stubStreamRepo{}
	invites := NewInviteService(testInviteSecret)
	svc := NewRoomService(rooms, participants, streams, invites, &stubLiveKit{}, NewStreamService(rooms, &stubParticipantRepo{}, streams, &stubIngress{}, ""), testRoomTTL, testMaxParticipants)

	res, err := svc.CreateRoom(context.Background(), "Alice", "", domain.ModeStream)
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

	if _, err := svc.PreviewRoom(t.Context(), joinTokenFor(room)); !errors.Is(err, domain.ErrInvalidInviteToken) {
		t.Fatalf("preview with expired invitation: %v", err)
	}
	// Token is still valid; the room itself is past its expiry.
	token := joinTokenExpiring(room.RoomID, time.Now().UTC().Add(time.Hour))
	if _, err := svc.PreviewRoom(t.Context(), token); !errors.Is(err, domain.ErrRoomExpired) {
		t.Fatalf("expired preview: %v", err)
	}
	if _, err := svc.JoinRoom(context.Background(), token, "Bob"); !errors.Is(err, domain.ErrRoomExpired) {
		t.Fatalf("expected ErrRoomExpired, got %v", err)
	}
}

func TestJoinRoomRejectsFullRoom(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
	for i := 0; i < testMaxParticipants; i++ {
		id := fmt.Sprintf("p-%d", i)
		participants.byID[id] = &domain.ParticipantSession{
			ParticipantSessionID: id,
			RoomID:               room.RoomID,
			DisplayName:          "Member",
			Role:                 "member",
			JoinedAt:             time.Now().UTC(),
		}
	}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.JoinRoom(context.Background(), joinTokenFor(room), "Bob"); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("expected ErrRoomFull at %d active participants, got %v", testMaxParticipants, err)
	}
	if len(participants.created) != 0 {
		t.Fatalf("a full room must not persist a joining participant, got %d created", len(participants.created))
	}
}

func TestJoinRoomCreatesParticipantBelowCapacity(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
	}}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	res, err := svc.JoinRoom(context.Background(), joinTokenFor(room), "Bob")
	if err != nil {
		t.Fatalf("JoinRoom returned error: %v", err)
	}
	joined, ok := participants.byID[res.ParticipantSessionID]
	if !ok {
		t.Fatal("joining participant was not persisted through CreateIfCapacity")
	}
	if joined.Role != "member" || joined.RoomID != room.RoomID {
		t.Fatalf("joined participant = %+v, want member of %s", joined, room.RoomID)
	}
}

// A room state failure must win over the capacity check: the service rejects a
// closed or expired room before it ever asks the repository to insert.
func TestJoinRoomStateCheckedBeforeCapacity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(r *domain.Room)
		want   error
	}{
		{name: "closed", mutate: func(r *domain.Room) { r.Status = "closed" }, want: domain.ErrRoomClosed},
		{name: "expired", mutate: func(r *domain.Room) { r.ExpiresAt = time.Now().UTC().Add(-time.Hour) }, want: domain.ErrRoomExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			room := validRoomForJoin()
			tc.mutate(room)
			rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
			participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
			for i := 0; i < testMaxParticipants; i++ {
				id := fmt.Sprintf("p-%d", i)
				participants.byID[id] = &domain.ParticipantSession{
					ParticipantSessionID: id,
					RoomID:               room.RoomID,
					Role:                 "member",
					JoinedAt:             time.Now().UTC(),
				}
			}
			svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

			token := joinTokenExpiring(room.RoomID, time.Now().UTC().Add(time.Hour))
			if _, err := svc.JoinRoom(context.Background(), token, "Bob"); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			if len(participants.created) != 0 {
				t.Fatalf("no participant may be created when the room state check fails, got %d", len(participants.created))
			}
		})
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

func TestRejoinRoomRejectsFullRoom(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	leftAt := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p-left": {
			ParticipantSessionID: "p-left",
			RoomID:               room.RoomID,
			DisplayName:          "Left",
			Role:                 "member",
			JoinedAt:             time.Now().UTC().Add(-time.Hour),
			LeftAt:               &leftAt,
		},
	}}
	for i := 0; i < testMaxParticipants; i++ {
		id := fmt.Sprintf("p-%d", i)
		participants.byID[id] = &domain.ParticipantSession{
			ParticipantSessionID: id,
			RoomID:               room.RoomID,
			DisplayName:          "Member",
			Role:                 "member",
			JoinedAt:             time.Now().UTC(),
		}
	}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.RejoinRoom(context.Background(), "p-left"); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("expected ErrRoomFull rejoin at %d active participants, got %v", testMaxParticipants, err)
	}
	if participants.byID["p-left"].LeftAt == nil {
		t.Fatal("a rejected rejoin must leave left_at unchanged")
	}
}

func TestRejoinRoomReactivatesBelowCapacity(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	leftAt := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p-left": {
			ParticipantSessionID: "p-left",
			RoomID:               room.RoomID,
			DisplayName:          "Left",
			Role:                 "member",
			JoinedAt:             time.Now().UTC().Add(-time.Hour),
			LeftAt:               &leftAt,
		},
	}}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.RejoinRoom(context.Background(), "p-left"); err != nil {
		t.Fatalf("RejoinRoom returned error: %v", err)
	}
	if participants.byID["p-left"].LeftAt != nil {
		t.Fatal("a successful rejoin must clear left_at")
	}
	if len(participants.clearCalls) != 1 || participants.clearCalls[0] != "p-left" {
		t.Fatalf("expected ClearLeftAtIfCapacity for p-left, got %v", participants.clearCalls)
	}
}

func TestRejoinRoomIsIdempotentWhenAlreadyActiveAtCap(t *testing.T) {
	room := validRoomForJoin()
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
	for i := 0; i < testMaxParticipants; i++ {
		id := fmt.Sprintf("p-%d", i)
		participants.byID[id] = &domain.ParticipantSession{
			ParticipantSessionID: id,
			RoomID:               room.RoomID,
			DisplayName:          "Member",
			Role:                 "member",
			JoinedAt:             time.Now().UTC(),
		}
	}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.RejoinRoom(context.Background(), "p-0"); err != nil {
		t.Fatalf("an already-active participant must rejoin idempotently at the cap, got %v", err)
	}
}

func moderationFixture() (*stubRoomRepo, *stubParticipantRepo, *stubLiveKit, *RoomService) {
	room := validRoomForJoin()
	room.OwnerSessionID = "owner-1"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1":  {PublicID: "p_owner-1", ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
		"member-1": {PublicID: "p_member-1", ParticipantSessionID: "member-1", RoomID: room.RoomID, DisplayName: "Bob", Role: "member"},
		"other-1":  {PublicID: "p_other-1", ParticipantSessionID: "other-1", RoomID: "room-b", DisplayName: "Eve", Role: "member"},
	}}
	lk := &stubLiveKit{}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, lk, &stubIngress{})
	return rooms, participants, lk, svc
}

func TestMuteRequiresOwner(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	err := svc.MuteParticipant(context.Background(), "room-a", "member-1", "p_owner-1", true)
	if !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("a non-owner request must not reach LiveKit")
	}
}

func TestMuteRejectsSelf(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_owner-1", true); err == nil {
		t.Fatal("expected the owner self-mute to be rejected")
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("a self-mute must not reach LiveKit")
	}
}

func TestMuteRejectsTargetInOtherRoom(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_other-1", true); err == nil {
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

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_member-1", true); err == nil {
		t.Fatal("expected an inactive target to be rejected")
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("an inactive target must not reach LiveKit")
	}
}

func TestMuteIsIdempotent(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	participants.byID["member-1"].MutedByOwner = true

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_member-1", true); err != nil {
		t.Fatalf("unexpected error on idempotent mute: %v", err)
	}
	if len(lk.muteCalls) != 0 {
		t.Fatal("an idempotent mute must not toggle the track twice")
	}
}

func TestMuteMirrorsMetadata(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_member-1", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lk.muteCalls) != 1 {
		t.Fatalf("expected one LiveKit mute call, got %d", len(lk.muteCalls))
	}
	if lk.muteCalls[0] != "p_member-1" {
		t.Fatalf("mute must target the public_id identity, got %v", lk.muteCalls)
	}
	if len(lk.metadata) != 1 || !strings.Contains(lk.metadata[0], `"muted_by_owner":true`) {
		t.Fatalf("expected metadata {\"muted_by_owner\":true}, got %v", lk.metadata)
	}
}

func TestMuteRollsBackOnLiveKitFailure(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	lk.muteErr = errors.New("livekit down")

	if err := svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_member-1", true); err == nil {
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

// TestLeaveByBroadcasterDelegatesToStreamEnder proves the leave path does not
// duplicate the termination sequence: RoomService hands the active stream to
// the StreamEnder and never ends the session or clears the slot itself.
func TestLeaveByBroadcasterDelegatesToStreamEnder(t *testing.T) {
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
	ender := &stubStreamEnder{}
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), &stubLiveKit{}, ender, testRoomTTL, testMaxParticipants)

	if err := svc.LeaveRoom(context.Background(), "owner-1"); err != nil {
		t.Fatalf("LeaveRoom returned error: %v", err)
	}
	if len(ender.calls) != 1 || ender.calls[0].StreamSessionID != "s1" {
		t.Fatalf("expected exactly one EndActiveStream call for s1, got %v", ender.calls)
	}
	if len(streams.ended) != 0 {
		t.Fatalf("RoomService must not end the stream itself, got ended=%v", streams.ended)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s1" {
		t.Fatalf("RoomService must not clear the slot itself, got %v", room.ActiveStreamSessionID)
	}
}

// TestLeaveContinuesWhenStreamEnderFails guards that a failed stream end never
// blocks the participant's leave.
func TestLeaveContinuesWhenStreamEnderFails(t *testing.T) {
	room := validRoomForJoin()
	room.OwnerSessionID = "owner-1"
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
	}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {StreamSessionID: "s1", RoomID: room.RoomID, ParticipantSessionID: "owner-1", State: "starting"},
	}}
	ender := &stubStreamEnder{err: errors.New("stream end failed")}
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), &stubLiveKit{}, ender, testRoomTTL, testMaxParticipants)

	if err := svc.LeaveRoom(context.Background(), "owner-1"); err != nil {
		t.Fatalf("LeaveRoom must succeed even when the stream end fails, got %v", err)
	}
	if len(participants.leftCalls) != 1 || participants.leftCalls[0] != "owner-1" {
		t.Fatalf("expected left_at to be set for owner-1, got %v", participants.leftCalls)
	}
	if len(ender.calls) != 1 {
		t.Fatalf("expected one EndActiveStream attempt, got %d", len(ender.calls))
	}
}

// closeRoomFixture builds a RoomService over one open room with an owner, a
// member and an already-left participant, so close-room tests can assert
// exactly who gets disconnected.
func closeRoomFixture() (*stubRoomRepo, *stubParticipantRepo, *stubLiveKit, *RoomService, *domain.Room) {
	room := validRoomForJoin()
	room.RoomID = "room-close"
	room.OwnerSessionID = "owner-1"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	left := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1":  {PublicID: "p_owner-1", ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
		"member-1": {PublicID: "p_member-1", ParticipantSessionID: "member-1", RoomID: room.RoomID, DisplayName: "Bob", Role: "member"},
		"left-1":   {PublicID: "p_left-1", ParticipantSessionID: "left-1", RoomID: room.RoomID, DisplayName: "Carol", Role: "member", LeftAt: &left},
	}}
	lk := &stubLiveKit{}
	svc := NewRoomService(rooms, participants, &stubStreamRepo{}, NewInviteService(testInviteSecret), lk, &stubStreamEnder{}, testRoomTTL, testMaxParticipants)
	return rooms, participants, lk, svc, room
}

func TestCloseRoomRequiresOwner(t *testing.T) {
	_, participants, lk, svc, room := closeRoomFixture()

	if _, err := svc.CloseRoom(context.Background(), room.RoomID, "member-1"); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if room.Status != "open" {
		t.Fatalf("a rejected close must leave the room open, got %q", room.Status)
	}
	if len(lk.removeCalls) != 0 {
		t.Fatal("a rejected close must not reach LiveKit")
	}
	if len(participants.leftCalls) != 0 {
		t.Fatal("a rejected close must not set left_at")
	}
}

func TestCloseRoomUnknownRoom(t *testing.T) {
	_, _, _, svc, _ := closeRoomFixture()

	if _, err := svc.CloseRoom(context.Background(), "room-missing", "owner-1"); !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("expected ErrRoomNotFound, got %v", err)
	}
}

func TestCloseRoomMarksClosedAndDisconnectsActiveParticipants(t *testing.T) {
	rooms, participants, lk, svc, room := closeRoomFixture()

	res, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1")
	if err != nil {
		t.Fatalf("CloseRoom returned error: %v", err)
	}
	if !res.Closed {
		t.Fatal("CloseRoom result must report closed=true")
	}
	if got := rooms.rooms[room.RoomID].Status; got != "closed" {
		t.Fatalf("room status = %q, want closed", got)
	}

	// Every active participant (owner included) is removed from LiveKit and
	// marked left; the already-left participant is untouched.
	if len(lk.removeCalls) != 2 || lk.removeCalls[0] != "p_owner-1" && lk.removeCalls[1] != "p_owner-1" || len(participants.leftCalls) != 2 {
		t.Fatalf("expected RemoveParticipant + left_at for owner-1 and member-1, got removes=%v lefts=%v", lk.removeCalls, participants.leftCalls)
	}
	for _, id := range []string{"owner-1", "member-1"} {
		if !contains(lk.removeCalls, "p_"+id) {
			t.Fatalf("participant %s must be removed from LiveKit, got %v", id, lk.removeCalls)
		}
		if !contains(participants.leftCalls, id) {
			t.Fatalf("participant %s must have left_at set, got %v", id, participants.leftCalls)
		}
	}
	if contains(lk.removeCalls, "p_left-1") || contains(participants.leftCalls, "left-1") {
		t.Fatal("an already-left participant must not be touched by the close")
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// TestCloseRoomIsIdempotent pins the repeat-close contract: a second close
// of an already-closed room succeeds without repeating any effect.
func TestCloseRoomIsIdempotent(t *testing.T) {
	rooms, participants, lk, svc, room := closeRoomFixture()

	if _, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1"); err != nil {
		t.Fatalf("first CloseRoom returned error: %v", err)
	}
	res, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1")
	if err != nil {
		t.Fatalf("second CloseRoom returned error: %v", err)
	}
	if !res.Closed {
		t.Fatal("a repeated close must still report closed=true")
	}
	if rooms.rooms[room.RoomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[room.RoomID].Status)
	}
	if len(lk.removeCalls) != 2 || len(participants.leftCalls) != 2 {
		t.Fatalf("a repeated close must not repeat effects, got removes=%v lefts=%v", lk.removeCalls, participants.leftCalls)
	}
}

// TestCloseRoomReportsSuccessWhenListActiveParticipantsFails pins the
// best-effort close contract: after the status commit a failing
// ListActiveByRoom is logged and the close still reports success — the
// reconciliation pass retries the disconnect + left_at pair for sessions
// still marked active on later ticks.
func TestCloseRoomReportsSuccessWhenListActiveParticipantsFails(t *testing.T) {
	room := validRoomForJoin()
	room.OwnerSessionID = "owner-1"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{listErr: errors.New("db unavailable")}
	lk := &stubLiveKit{}
	ender := &stubStreamEnder{}
	svc := NewRoomService(rooms, participants, &stubStreamRepo{}, NewInviteService(testInviteSecret), lk, ender, testRoomTTL, testMaxParticipants)

	res, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1")
	if err != nil {
		t.Fatalf("CloseRoom must report success after the status commit despite a failing ListActiveByRoom, got %v", err)
	}
	if !res.Closed {
		t.Fatal("CloseRoom result must report closed=true")
	}
	if rooms.rooms[room.RoomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[room.RoomID].Status)
	}
	if len(lk.removeCalls) != 0 || len(participants.leftCalls) != 0 {
		t.Fatalf("no disconnect work may run when the active list cannot be read, removes=%v lefts=%v", lk.removeCalls, participants.leftCalls)
	}
}

// TestCloseRoomDelegatesToStreamEnder proves the close path does not
// duplicate the termination sequence: the active stream is handed to the
// StreamEnder exactly once and the room layer never ends it itself.
func TestCloseRoomDelegatesToStreamEnder(t *testing.T) {
	room := validRoomForJoin()
	room.RoomID = "room-close"
	room.OwnerSessionID = "owner-1"
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {PublicID: "p_owner-1", ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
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
	ender := &stubStreamEnder{}
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), &stubLiveKit{}, ender, testRoomTTL, testMaxParticipants)

	if _, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1"); err != nil {
		t.Fatalf("CloseRoom returned error: %v", err)
	}
	if len(ender.calls) != 1 || ender.calls[0].StreamSessionID != "s1" {
		t.Fatalf("expected exactly one EndActiveStream call for s1, got %v", ender.calls)
	}
	if len(streams.ended) != 0 {
		t.Fatalf("RoomService must not end the stream itself, got ended=%v", streams.ended)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s1" {
		t.Fatalf("RoomService must not clear the slot itself, got %v", room.ActiveStreamSessionID)
	}
}

// TestCloseRoomContinuesWhenStreamEnderFails guards that a failed stream end
// never blocks the room close: the status is still flipped and the
// participants are still disconnected.
func TestCloseRoomContinuesWhenStreamEnderFails(t *testing.T) {
	room := validRoomForJoin()
	room.RoomID = "room-close"
	room.OwnerSessionID = "owner-1"
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {PublicID: "p_owner-1", ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
	}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {StreamSessionID: "s1", RoomID: room.RoomID, ParticipantSessionID: "owner-1", State: "starting"},
	}}
	ender := &stubStreamEnder{err: errors.New("stream end failed")}
	lk := &stubLiveKit{}
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), lk, ender, testRoomTTL, testMaxParticipants)

	res, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1")
	if err != nil {
		t.Fatalf("CloseRoom must succeed even when the stream end fails, got %v", err)
	}
	if !res.Closed {
		t.Fatal("CloseRoom result must report closed=true")
	}
	if rooms.rooms[room.RoomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[room.RoomID].Status)
	}
	if len(ender.calls) != 1 {
		t.Fatalf("expected one EndActiveStream attempt, got %d", len(ender.calls))
	}
	if len(lk.removeCalls) != 1 || lk.removeCalls[0] != "p_owner-1" {
		t.Fatalf("participants must still be disconnected, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 1 || participants.leftCalls[0] != "owner-1" {
		t.Fatalf("left_at must still be set, got %v", participants.leftCalls)
	}
}

// TestCloseRoomEndsStreamClaimedDuringClose pins the post-commit re-check:
// the close resolves the active stream from the stream repository after the
// status commit — not from the pre-close snapshot — so a start that claims
// the slot in the window between the close's room read and its status commit
// is still terminated with the room.
func TestCloseRoomEndsStreamClaimedDuringClose(t *testing.T) {
	room := validRoomForJoin()
	room.RoomID = "room-close"
	room.OwnerSessionID = "owner-1"
	// No active-stream snapshot on the room: the slot was claimed after the
	// close read it, but the stream row is already live in the repository.
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {PublicID: "p_owner-1", ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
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
	ender := &stubStreamEnder{}
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), &stubLiveKit{}, ender, testRoomTTL, testMaxParticipants)

	if _, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1"); err != nil {
		t.Fatalf("CloseRoom returned error: %v", err)
	}
	if len(ender.calls) != 1 || ender.calls[0].StreamSessionID != "s1" {
		t.Fatalf("the stream claimed during the close must still be ended via StreamEnder, got %v", ender.calls)
	}
	if rooms.rooms[room.RoomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[room.RoomID].Status)
	}
}

// TestReconcileClosedRoomsReDisconnectsActiveSessions proves the
// reconciliation pass re-runs the best-effort close effects: every session a
// failed close left active in a closed room is removed from LiveKit and
// marked left, while the already-left session is untouched.
func TestReconcileClosedRoomsReDisconnectsActiveSessions(t *testing.T) {
	rooms, participants, lk, svc, _ := closeRoomFixture()
	rooms.closedRoomIDs = []string{"room-close"}

	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("ReconcileClosedRooms returned error: %v", err)
	}

	// owner-1 and member-1 were still active; left-1 was already left.
	removeFor := map[string]bool{}
	for _, id := range lk.removeCalls {
		removeFor[id] = true
	}
	if len(lk.removeCalls) != 2 || !removeFor["p_owner-1"] || !removeFor["p_member-1"] {
		t.Fatalf("expected RemoveParticipant for owner-1 and member-1, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 2 {
		t.Fatalf("expected left_at writes for the two active sessions, got %v", participants.leftCalls)
	}
	for _, id := range participants.leftCalls {
		if id != "owner-1" && id != "member-1" {
			t.Fatalf("unexpected left_at write target %q, want owner-1 or member-1", id)
		}
	}
}

// TestReconcileClosedRoomsIsIdempotentForCleanRooms proves a closed room
// whose close effects all succeeded produces no reconciliation work.
func TestReconcileClosedRoomsIsIdempotentForCleanRooms(t *testing.T) {
	rooms, participants, lk, svc, _ := closeRoomFixture()
	rooms.closedRoomIDs = []string{"room-close"}
	left := time.Now().UTC()
	for _, p := range participants.byID {
		p.LeftAt = &left
	}

	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("ReconcileClosedRooms returned error: %v", err)
	}

	if len(lk.removeCalls) != 0 || len(participants.leftCalls) != 0 {
		t.Fatalf("a fully processed closed room must produce no calls, got removeCalls=%v leftCalls=%v", lk.removeCalls, participants.leftCalls)
	}
}

// TestReconcileClosedRoomsContinuesWhenRemoveParticipantFails proves a
// failing LiveKit removal does not write the orphan away: the session stays
// marked active (no left_at write), so the next tick retries the
// disconnect + left_at pair until the room expires and is reaped.
func TestReconcileClosedRoomsContinuesWhenRemoveParticipantFails(t *testing.T) {
	rooms, participants, lk, svc, _ := closeRoomFixture()
	rooms.closedRoomIDs = []string{"room-close"}
	lk.removeErr = errors.New("livekit down")

	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("ReconcileClosedRooms must not fail on LiveKit errors, got %v", err)
	}
	if len(lk.removeCalls) != 2 {
		t.Fatalf("both participants must still be attempted, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 0 {
		t.Fatalf("a failed removal must not write left_at; sessions must stay retryable, got %v", participants.leftCalls)
	}
}

// TestReconcileClosedRoomsOnlyTouchesClosedRooms proves the pass only
// touches the rooms the repository reports: an open room with active
// sessions is never reconciled.
func TestReconcileClosedRoomsOnlyTouchesClosedRooms(t *testing.T) {
	rooms, participants, lk, svc, _ := closeRoomFixture()
	rooms.closedRoomIDs = []string{"some-other-closed-room"}

	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("ReconcileClosedRooms returned error: %v", err)
	}

	if len(lk.removeCalls) != 0 || len(participants.leftCalls) != 0 {
		t.Fatalf("an open room must not be reconciled, got removeCalls=%v leftCalls=%v", lk.removeCalls, participants.leftCalls)
	}
}

// TestReconcileClosedRoomsEndsOrphanStream pins the closed-room stream
// backstop: a start slipping between CloseRoom's status commit and its
// post-commit re-read — or after the re-read, while the participant loop
// runs — can leave a live WHIP ingress and a 409-locked slot in a closed
// room. The reconciliation pass treats any active stream attached to a
// closed room as an orphan and runs the full termination sequence on it
// (real StreamService as the StreamEnder: delete ingress -> end session ->
// release slot); once ended, the next pass leaves the room untouched.
func TestReconcileClosedRoomsEndsOrphanStream(t *testing.T) {
	room := validRoomForJoin()
	room.RoomID = "room-close"
	room.OwnerSessionID = "owner-1"
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}, closedRoomIDs: []string{room.RoomID}}
	// No active participant sessions: the participant part of the pass is a
	// no-op; the orphan stream is the only work to do.
	participants := &stubParticipantRepo{}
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
	svc := NewRoomService(rooms, participants, streams, NewInviteService(testInviteSecret), &stubLiveKit{},
		NewStreamService(rooms, participants, streams, ingress, ""), testRoomTTL, testMaxParticipants)

	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("ReconcileClosedRooms returned error: %v", err)
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-1" {
		t.Fatalf("the orphan ingress must be deleted, got %v", ingress.deleted)
	}
	if streams.streams["s1"].EndedAt == nil {
		t.Fatal("the orphan stream session must be marked ended")
	}
	if rooms.rooms[room.RoomID].ActiveStreamSessionID != nil {
		t.Fatalf("the room's slot must be released, got %v", rooms.rooms[room.RoomID].ActiveStreamSessionID)
	}

	// Idempotent across ticks: with the orphan ended, the next pass is a no-op.
	if err := svc.ReconcileClosedRooms(context.Background()); err != nil {
		t.Fatalf("second ReconcileClosedRooms returned error: %v", err)
	}
	if len(ingress.deleted) != 1 {
		t.Fatalf("an ended orphan must not be re-ended, got ingress deletions %v", ingress.deleted)
	}
}

// TestCloseRoomContinuesWhenRemoveParticipantFails guards that a failed
// LiveKit disconnect of one participant neither fails the close nor skips
// the remaining participants — and leaves the failed session marked active
// (no left_at write), so the close-reconciliation pass retries the
// disconnect + left_at pair instead of writing the orphan connection away.
func TestCloseRoomContinuesWhenRemoveParticipantFails(t *testing.T) {
	_, participants, lk, svc, room := closeRoomFixture()
	lk.removeErrFor = map[string]error{"p_owner-1": errors.New("livekit down")}

	res, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1")
	if err != nil {
		t.Fatalf("CloseRoom must succeed even when a LiveKit removal fails, got %v", err)
	}
	if !res.Closed {
		t.Fatal("CloseRoom result must report closed=true")
	}
	if len(lk.removeCalls) != 2 {
		t.Fatalf("both participants must be attempted, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 1 || participants.leftCalls[0] != "member-1" {
		t.Fatalf("only member-1 must be marked left; owner-1 must stay active for reconciliation, got %v", participants.leftCalls)
	}
}

// TestJoinRoomAfterClose pins the room-state gate: joining a closed room is
// rejected with ErrRoomClosed (surfaced by the handler as 410 ROOM_UNAVAILABLE).
func TestJoinRoomAfterClose(t *testing.T) {
	rooms, _, _, svc, room := closeRoomFixture()

	if _, err := svc.CloseRoom(context.Background(), room.RoomID, "owner-1"); err != nil {
		t.Fatalf("CloseRoom returned error: %v", err)
	}

	token := joinTokenExpiring(room.RoomID, time.Now().UTC().Add(time.Hour))
	if _, err := svc.JoinRoom(context.Background(), token, "Latecomer"); !errors.Is(err, domain.ErrRoomClosed) {
		t.Fatalf("expected ErrRoomClosed after close, got %v", err)
	}
	if rooms.rooms[room.RoomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[room.RoomID].Status)
	}
}

func TestKickRequiresOwner(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	err := svc.KickParticipant(context.Background(), "room-a", "member-1", "p_owner-1")
	if !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a non-owner kick must not reach LiveKit or the repository")
	}
}

func TestKickRejectsSelf(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_owner-1")
	if err == nil {
		t.Fatal("expected the owner self-kick to be rejected")
	}
	if errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("a self-kick is a plain error, not ErrNotOwner: %v", err)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a self-kick must not reach LiveKit or the repository")
	}
}

func TestKickRejectsTargetInOtherRoom(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_other-1")
	if err == nil {
		t.Fatal("expected a target in another room to be rejected")
	}
	if errors.Is(err, domain.ErrNotOwner) || errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("a cross-room kick is a plain error, got sentinel %v", err)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a cross-room kick must not reach LiveKit or the repository")
	}
}

func TestKickRemovesParticipantAndMarksKicked(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	if err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_member-1"); err != nil {
		t.Fatalf("KickParticipant returned error: %v", err)
	}
	if len(lk.removeCalls) != 1 || lk.removeCalls[0] != "p_member-1" {
		t.Fatalf("expected one RemoveParticipant for the public id p_member-1, got %v", lk.removeCalls)
	}
	if len(participants.kickCalls) != 1 || participants.kickCalls[0] != "member-1" {
		t.Fatalf("expected one repo Kick for member-1, got %v", participants.kickCalls)
	}
	target := participants.byID["member-1"]
	if !target.Kicked {
		t.Fatal("the target must be marked kicked")
	}
	if target.LeftAt == nil {
		t.Fatal("the target must be marked left")
	}
}

func TestKickIsIdempotentWhenTargetAlreadyLeft(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	left := time.Now().UTC()
	participants.byID["member-1"].LeftAt = &left

	if err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_member-1"); err != nil {
		t.Fatalf("a repeated kick must be an idempotent success, got %v", err)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatalf("an idempotent kick must not call LiveKit or the repository, got removes=%v kicks=%v", lk.removeCalls, participants.kickCalls)
	}
}

func TestKickIsIdempotentOnRepeat(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	if err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_member-1"); err != nil {
		t.Fatalf("first kick: %v", err)
	}
	if err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_member-1"); err != nil {
		t.Fatalf("second kick: %v", err)
	}
	if len(lk.removeCalls) != 1 || len(participants.kickCalls) != 1 {
		t.Fatalf("a repeated kick must not repeat effects, got removes=%v kicks=%v", lk.removeCalls, participants.kickCalls)
	}
}

func TestKickFailsWhenLiveKitRemoveFails(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	lk.removeErr = errors.New("livekit down")

	err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "p_member-1")
	if err == nil {
		t.Fatal("expected an error when the LiveKit removal fails")
	}
	if len(participants.kickCalls) != 0 {
		t.Fatalf("the repo Kick must not run when LiveKit removal fails, got %v", participants.kickCalls)
	}
	if participants.byID["member-1"].Kicked || participants.byID["member-1"].LeftAt != nil {
		t.Fatal("a failed kick must leave the target untouched")
	}
}

func TestKickMissingTargetIsNotFound(t *testing.T) {
	_, participants, lk, svc := moderationFixture()

	err := svc.KickParticipant(context.Background(), "room-a", "owner-1", "ghost")
	if !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("expected ErrParticipantNotFound for an unknown target, got %v", err)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("an unknown target must not reach LiveKit or the repository")
	}
}

func TestKickUnknownRoomIsNotFound(t *testing.T) {
	_, _, lk, svc := moderationFixture()

	err := svc.KickParticipant(context.Background(), "room-missing", "owner-1", "p_member-1")
	if !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("expected ErrRoomNotFound for an unknown room, got %v", err)
	}
	if len(lk.removeCalls) != 0 {
		t.Fatal("an unknown room must not reach LiveKit")
	}
}

func TestRejoinRoomRejectsKickedSession(t *testing.T) {
	room := validRoomForJoin()
	left := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p-kicked": {
			ParticipantSessionID: "p-kicked",
			RoomID:               room.RoomID,
			DisplayName:          "Kicked",
			Role:                 "member",
			Kicked:               true,
			JoinedAt:             time.Now().UTC().Add(-time.Hour),
			LeftAt:               &left,
		},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	if _, err := svc.RejoinRoom(context.Background(), "p-kicked"); !errors.Is(err, domain.ErrParticipantKicked) {
		t.Fatalf("expected ErrParticipantKicked, got %v", err)
	}
	if participants.byID["p-kicked"].LeftAt == nil {
		t.Fatal("a rejected rejoin must leave left_at set")
	}
	if len(participants.clearCalls) != 0 {
		t.Fatalf("a kicked session must not be reactivated, clearCalls=%v", participants.clearCalls)
	}
}

func TestJoinRoomAfterKickCreatesNewSession(t *testing.T) {
	room := validRoomForJoin()
	left := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p-kicked": {
			ParticipantSessionID: "p-kicked",
			RoomID:               room.RoomID,
			DisplayName:          "Bob",
			Role:                 "member",
			Kicked:               true,
			JoinedAt:             time.Now().UTC().Add(-time.Hour),
			LeftAt:               &left,
		},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	svc := newRoomServiceForTest(rooms, participants, &stubStreamRepo{}, &stubLiveKit{}, &stubIngress{})

	res, err := svc.JoinRoom(context.Background(), joinTokenFor(room), "Bob")
	if err != nil {
		t.Fatalf("a fresh join with the invite token must succeed after a kick, got %v", err)
	}
	if res.ParticipantSessionID == "p-kicked" {
		t.Fatal("a fresh join must create a new participant session, not reuse the kicked one")
	}
	if _, ok := participants.byID[res.ParticipantSessionID]; !ok {
		t.Fatal("the new session must be persisted")
	}
}

func TestMuteRetryRepairsMetadata(t *testing.T) {
	_, participants, lk, svc := moderationFixture()
	lk.metadataErr = errors.New("unavailable")
	mute := func() error {
		return svc.MuteParticipant(context.Background(), "room-a", "owner-1", "p_member-1", true)
	}
	if mute() == nil {
		t.Fatal("missing failure")
	}
	participants.byID["member-1"].MutedByOwner = participants.mutedStates["member-1"]
	lk.metadataErr = nil
	if err := mute(); err != nil {
		t.Fatal(err)
	}
	if len(lk.metadata) != 2 || len(lk.muteCalls) != 1 {
		t.Fatal("retry must only repair metadata")
	}
}
