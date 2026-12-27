package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func insertRoomForStreamTest(t *testing.T, repo *RoomRepo, roomID string) {
	t.Helper()
	now := time.Now().UTC()
	if err := repo.Create(context.Background(), &domain.Room{
		RoomID:          roomID,
		InviteTokenHash: "hash-" + roomID,
		Status:          "open",
		OwnerSessionID:  "owner-1",
		CreatedAt:       now,
		ExpiresAt:       now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("create room: %v", err)
	}
}

func insertOwnerForSlot(t *testing.T, repo *RoomRepo, roomID string) {
	t.Helper()
	if err := NewParticipantRepo(repo.db).Create(t.Context(), &domain.ParticipantSession{ParticipantSessionID: "owner-1", RoomID: roomID, Role: "owner", JoinedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

// TestRoomCountActive pins the active-rooms definition used by the
// corvoicer_active_rooms gauge: open rooms whose expiry is still in the
// future (DeleteExpired is broader since room closing: it also reaps expired
// closed rooms, which this gauge never counts).
func TestRoomCountActive(t *testing.T) {
	db := openMigratedDB(t)
	repo := NewRoomRepo(db)
	ctx := context.Background()
	now := time.Now().UTC()

	createRoom := func(id, status string, expiresAt time.Time) {
		t.Helper()
		if err := repo.Create(ctx, &domain.Room{
			RoomID:          id,
			InviteTokenHash: "hash-" + id,
			Status:          status,
			OwnerSessionID:  "owner-" + id,
			CreatedAt:       now,
			ExpiresAt:       expiresAt,
		}); err != nil {
			t.Fatalf("create room %s: %v", id, err)
		}
	}

	createRoom("r1", "open", now.Add(time.Hour))
	createRoom("r2", "open", now.Add(24*time.Hour))
	// Expired but still open: not active.
	createRoom("r3", "open", now.Add(-time.Minute))
	// Closed with a future expiry: not active.
	createRoom("r4", "closed", now.Add(time.Hour))

	count, err := repo.CountActive(ctx)
	if err != nil {
		t.Fatalf("CountActive: %v", err)
	}
	if count != 2 {
		t.Fatalf("CountActive = %d, want 2", count)
	}
}

func TestClaimActiveStreamIsExclusive(t *testing.T) {
	db := openMigratedDB(t)
	repo := NewRoomRepo(db)
	insertRoomForStreamTest(t, repo, "room-1")
	insertOwnerForSlot(t, repo, "room-1")
	ctx := context.Background()

	if err := repo.ClaimActiveStream(ctx, "room-1", "s1", "owner-1", 0); err != nil {
		t.Fatalf("first ClaimActiveStream: %v", err)
	}
	if err := repo.ClaimActiveStream(ctx, "room-1", "s2", "owner-1", 0); !errors.Is(err, domain.ErrStreamSlotOccupied) {
		t.Fatalf("second ClaimActiveStream: expected ErrStreamSlotOccupied, got %v", err)
	}

	room, err := repo.GetByID(ctx, "room-1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s1" {
		t.Fatalf("slot must hold the first stream id, got %v", room.ActiveStreamSessionID)
	}
}

func TestClearActiveStreamOnlyReleasesOwningStream(t *testing.T) {
	db := openMigratedDB(t)
	repo := NewRoomRepo(db)
	insertRoomForStreamTest(t, repo, "room-1")
	insertOwnerForSlot(t, repo, "room-1")
	ctx := context.Background()

	if err := repo.ClaimActiveStream(ctx, "room-1", "s1", "owner-1", 0); err != nil {
		t.Fatalf("ClaimActiveStream: %v", err)
	}

	// A stale cleanup carrying a different stream id must be a no-op.
	if err := repo.ClearActiveStream(ctx, "room-1", "other-stream"); err != nil {
		t.Fatalf("ClearActiveStream(other): %v", err)
	}
	room, err := repo.GetByID(ctx, "room-1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s1" {
		t.Fatalf("foreign clear must not release the slot, got %v", room.ActiveStreamSessionID)
	}

	// Clearing with the owning stream id frees the slot.
	if err := repo.ClearActiveStream(ctx, "room-1", "s1"); err != nil {
		t.Fatalf("ClearActiveStream(s1): %v", err)
	}
	room, err = repo.GetByID(ctx, "room-1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be free after owning clear, got %v", *room.ActiveStreamSessionID)
	}

	// After release a new stream can claim the slot.
	if err := repo.ClaimActiveStream(ctx, "room-1", "s3", "owner-1", 0); err != nil {
		t.Fatalf("ClaimActiveStream after release: %v", err)
	}
}

// TestDeleteExpiredRemovesExpiredClosedRooms pins the status-free contract:
// DeleteExpired reaps every room past its expiry regardless of status, so a
// closed room that lingers until its TTL is deleted (cascading to its
// participant sessions) instead of living forever.
func TestDeleteExpiredRemovesExpiredClosedRooms(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	participants := NewParticipantRepo(db)
	ctx := context.Background()
	now := time.Now().UTC()

	createRoom := func(id, status string, expiresAt time.Time) {
		t.Helper()
		if err := rooms.Create(ctx, &domain.Room{
			RoomID:          id,
			InviteTokenHash: "hash-" + id,
			Status:          status,
			OwnerSessionID:  "owner-" + id,
			CreatedAt:       now,
			ExpiresAt:       expiresAt,
		}); err != nil {
			t.Fatalf("create room %s: %v", id, err)
		}
	}

	// Both expired rooms are reaped: the open one and the closed one.
	createRoom("r-expired-open", "open", now.Add(-time.Minute))
	createRoom("r-expired-closed", "closed", now.Add(-time.Minute))
	// Both live rooms survive: the open one and the closed one (closing a
	// room is not expiry — its rows stay until the TTL passes).
	createRoom("r-live-open", "open", now.Add(time.Hour))
	createRoom("r-live-closed", "closed", now.Add(time.Hour))

	// A participant of the expired closed room: the delete must cascade.
	if err := participants.Create(ctx, newParticipantForTest("p-closed", "r-expired-closed")); err != nil {
		t.Fatalf("create participant: %v", err)
	}
	// A participant of the surviving closed room: must stay.
	if err := participants.Create(ctx, newParticipantForTest("p-live", "r-live-closed")); err != nil {
		t.Fatalf("create participant: %v", err)
	}

	deleted, err := rooms.DeleteExpired(ctx)
	if err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteExpired deleted %d rooms, want 2 (expired open + expired closed)", deleted)
	}
	if _, err := rooms.GetByID(ctx, "r-expired-closed"); !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("expired closed room must be gone, got %v", err)
	}
	if _, err := participants.GetByID(ctx, "p-closed"); !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("the deleted closed room's participant must cascade away, got %v", err)
	}
	if _, err := rooms.GetByID(ctx, "r-live-closed"); err != nil {
		t.Fatalf("a closed room before expiry must survive, got %v", err)
	}
	if _, err := participants.GetByID(ctx, "p-live"); err != nil {
		t.Fatalf("the surviving closed room's participant must stay, got %v", err)
	}
}

func TestCinemaRosterFollowsPublicOrder(t *testing.T) {
	db := openMigratedDB(t)
	repo := NewRoomRepo(db)
	insertRoomForStreamTest(t, repo, "room-1")
	for id, public := range map[string]string{"a": "p_z", "z": "p_a"} {
		err := NewParticipantRepo(db).Create(t.Context(), &domain.ParticipantSession{ParticipantSessionID: id, PublicID: public, RoomID: "room-1", DisplayName: "Alex", Role: "member", JoinedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		err := repo.UpdateCinema(t.Context(), "room-1", func(_ domain.Room, people []domain.ParticipantSession, _ *domain.CinemaSession, _ bool) error {
			if len(people) != 2 || people[0].PublicID != "p_a" || people[1].PublicID != "p_z" {
				t.Fatal("names depend on private order")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
