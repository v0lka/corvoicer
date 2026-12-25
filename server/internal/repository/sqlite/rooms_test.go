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

// TestRoomCountActive pins the active-rooms definition used by the
// corvoicer_active_rooms gauge: open rooms whose expiry is still in the
// future (the inverse population of DeleteExpired).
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
	ctx := context.Background()

	if err := repo.ClaimActiveStream(ctx, "room-1", "s1"); err != nil {
		t.Fatalf("first ClaimActiveStream: %v", err)
	}
	if err := repo.ClaimActiveStream(ctx, "room-1", "s2"); !errors.Is(err, domain.ErrStreamSlotOccupied) {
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
	ctx := context.Background()

	if err := repo.ClaimActiveStream(ctx, "room-1", "s1"); err != nil {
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
	if err := repo.ClaimActiveStream(ctx, "room-1", "s3"); err != nil {
		t.Fatalf("ClaimActiveStream after release: %v", err)
	}
}
