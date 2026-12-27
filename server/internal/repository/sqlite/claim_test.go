package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// TestClaimActiveStreamLostRaceDiscriminators ties the WHERE predicates of
// ClaimActiveStream to the state the service classifier
// (StreamService.classifyClaimFailure) reads afterwards: every one of these
// races makes the conditional claim fail with ErrStreamSlotOccupied, so the
// service has to tell them apart by re-reading the room and the participant.
// The broadcast_close and broadcast_exit triggers bump broadcast_version in
// the same commit as a close, an owner leave and a kick, which is why the
// classifier checks room state and membership before the version.
func TestClaimActiveStreamLostRaceDiscriminators(t *testing.T) {
	cases := []struct {
		name string
		// actor is the participant claiming the slot; empty means the owner.
		actor string
		// setup runs before the client reads the version it claims with.
		setup func(t *testing.T, participants *ParticipantRepo)
		// race moves the room into the state that makes the claim lose.
		race func(t *testing.T, rooms *RoomRepo, participants *ParticipantRepo)
		// want asserts the field the classifier discriminates on.
		want func(t *testing.T, room *domain.Room, participant *domain.ParticipantSession)
	}{
		{
			name: "room closed",
			race: func(t *testing.T, rooms *RoomRepo, _ *ParticipantRepo) {
				if err := rooms.SetStatus(context.Background(), "room-1", "closed"); err != nil {
					t.Fatalf("SetStatus: %v", err)
				}
			},
			want: func(t *testing.T, room *domain.Room, _ *domain.ParticipantSession) {
				if room.Status != "closed" {
					t.Fatalf("room status = %q, want closed", room.Status)
				}
				if room.BroadcastVersion == 0 {
					t.Fatal("the broadcast_close trigger must bump broadcast_version in the same commit")
				}
			},
		},
		{
			name: "room expired",
			race: func(t *testing.T, rooms *RoomRepo, _ *ParticipantRepo) {
				// No repository call expires a room (expiry is time-based), so
				// the lifetime is moved into the past directly.
				past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
				if _, err := rooms.db.ExecContext(context.Background(),
					`UPDATE rooms SET expires_at=? WHERE room_id=?`, past, "room-1"); err != nil {
					t.Fatalf("expire room: %v", err)
				}
			},
			want: func(t *testing.T, room *domain.Room, _ *domain.ParticipantSession) {
				if time.Now().UTC().Before(room.ExpiresAt) {
					t.Fatalf("room must be expired, expires_at = %v", room.ExpiresAt)
				}
			},
		},
		{
			name: "owner departed",
			race: func(t *testing.T, _ *RoomRepo, participants *ParticipantRepo) {
				if err := participants.SetLeftAt(context.Background(), "owner-1"); err != nil {
					t.Fatalf("SetLeftAt: %v", err)
				}
			},
			want: func(t *testing.T, room *domain.Room, participant *domain.ParticipantSession) {
				if participant.LeftAt == nil {
					t.Fatal("the departed owner must have left_at set")
				}
				if room.BroadcastVersion == 0 {
					t.Fatal("the broadcast_exit trigger must bump broadcast_version in the same commit")
				}
			},
		},
		{
			name: "owner kicked",
			race: func(t *testing.T, _ *RoomRepo, participants *ParticipantRepo) {
				if err := participants.Kick(context.Background(), "owner-1"); err != nil {
					t.Fatalf("Kick: %v", err)
				}
			},
			want: func(t *testing.T, _ *domain.Room, participant *domain.ParticipantSession) {
				if !participant.Kicked || participant.LeftAt == nil {
					t.Fatalf("the kicked owner must have kicked and left_at set, got kicked=%v left_at=%v",
						participant.Kicked, participant.LeftAt)
				}
			},
		},
		{
			name: "stale broadcast version",
			race: func(t *testing.T, rooms *RoomRepo, _ *ParticipantRepo) {
				if err := rooms.UpdateBroadcast(context.Background(), "room-1",
					func(room *domain.Room, _ []domain.ParticipantSession) error {
						room.BroadcastVersion++
						return nil
					}); err != nil {
					t.Fatalf("UpdateBroadcast: %v", err)
				}
			},
			want: func(t *testing.T, room *domain.Room, _ *domain.ParticipantSession) {
				if room.BroadcastVersion == 0 {
					t.Fatal("a delegation change must bump broadcast_version")
				}
				if room.Status != "open" || room.ActiveStreamSessionID != nil {
					t.Fatalf("only the version changed, got status=%q slot=%v", room.Status, room.ActiveStreamSessionID)
				}
			},
		},
		{
			name:  "member without broadcast control",
			actor: "member-2",
			setup: func(t *testing.T, participants *ParticipantRepo) {
				if err := participants.Create(context.Background(), newParticipantForTest("member-2", "room-1")); err != nil {
					t.Fatalf("create member: %v", err)
				}
			},
			race: func(*testing.T, *RoomRepo, *ParticipantRepo) {},
			want: func(t *testing.T, room *domain.Room, participant *domain.ParticipantSession) {
				if participant.LeftAt != nil || participant.Kicked {
					t.Fatalf("the member itself is still active, got left_at=%v kicked=%v",
						participant.LeftAt, participant.Kicked)
				}
				if room.BroadcastState != "owner" || room.OwnerSessionID == participant.ParticipantSessionID {
					t.Fatalf("broadcast control must sit with the owner, got state=%q owner=%q",
						room.BroadcastState, room.OwnerSessionID)
				}
			},
		},
		{
			name: "genuinely occupied slot",
			race: func(t *testing.T, rooms *RoomRepo, _ *ParticipantRepo) {
				if err := rooms.ClaimActiveStream(context.Background(), "room-1", "s-other", "owner-1", 0); err != nil {
					t.Fatalf("claim by the first broadcaster: %v", err)
				}
			},
			want: func(t *testing.T, room *domain.Room, _ *domain.ParticipantSession) {
				if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s-other" {
					t.Fatalf("slot must hold the winning stream, got %v", room.ActiveStreamSessionID)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigratedDB(t)
			rooms := NewRoomRepo(db)
			participants := NewParticipantRepo(db)
			ctx := context.Background()
			insertRoomForStreamTest(t, rooms, "room-1")
			insertOwnerForSlot(t, rooms, "room-1")
			if tc.setup != nil {
				tc.setup(t, participants)
			}
			actor := tc.actor
			if actor == "" {
				actor = "owner-1"
			}
			room, err := rooms.GetByID(ctx, "room-1")
			if err != nil {
				t.Fatalf("GetByID: %v", err)
			}
			version := room.BroadcastVersion

			tc.race(t, rooms, participants)

			if err := rooms.ClaimActiveStream(ctx, "room-1", "s-1", actor, version); !errors.Is(err, domain.ErrStreamSlotOccupied) {
				t.Fatalf("ClaimActiveStream error = %v, want %v", err, domain.ErrStreamSlotOccupied)
			}

			room, err = rooms.GetByID(ctx, "room-1")
			if err != nil {
				t.Fatalf("GetByID after claim: %v", err)
			}
			participant, err := participants.GetByID(ctx, actor)
			if err != nil {
				t.Fatalf("GetByID participant %s: %v", actor, err)
			}
			if room.ActiveStreamSessionID != nil && *room.ActiveStreamSessionID == "s-1" {
				t.Fatal("a lost claim must not leave the slot claimed by s-1")
			}
			tc.want(t, room, participant)
		})
	}
}
