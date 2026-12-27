package sqlite

import (
	"context"
	"testing"
)

// TestPendingStopsIncludesRecoveringRowWhoseSlotWasReleased pins the second
// SELECT branch: releasePreparation can clear the slot while streams.End
// fails, leaving a `recovering` row with ended_at NULL that no room points at.
// Without that branch nothing would ever select the row again.
func TestPendingStopsIncludesRecoveringRowWhoseSlotWasReleased(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	participants := NewParticipantRepo(db)
	streams := NewStreamRepo(db)
	ctx := context.Background()
	insertRoomForStreamTest(t, rooms, "room-1")
	if err := participants.Create(ctx, newParticipantForTest("p-1", "room-1")); err != nil {
		t.Fatalf("create participant: %v", err)
	}
	if err := streams.Create(ctx, newStreamForTest("s1", "room-1")); err != nil {
		t.Fatalf("create stream: %v", err)
	}
	if err := streams.SetState(ctx, "s1", "recovering"); err != nil {
		t.Fatalf("SetState: %v", err)
	}

	// The slot is free, so only the orphan branch can return the row.
	ids, err := streams.PendingStops(ctx)
	if err != nil {
		t.Fatalf("PendingStops: %v", err)
	}
	if len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("PendingStops = %v, want [s1]", ids)
	}

	if err := streams.End(ctx, "s1"); err != nil {
		t.Fatalf("End: %v", err)
	}
	ids, err = streams.PendingStops(ctx)
	if err != nil {
		t.Fatalf("PendingStops after End: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("PendingStops after End = %v, want none", ids)
	}
}
