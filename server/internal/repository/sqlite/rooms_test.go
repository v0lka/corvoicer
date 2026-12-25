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
