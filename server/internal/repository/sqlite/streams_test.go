package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
)

func strPtrForStreamTest(s string) *string { return &s }

func newStreamForTest(id, roomID string) *domain.StreamSession {
	return &domain.StreamSession{
		StreamSessionID:            id,
		RoomID:                     roomID,
		ParticipantSessionID:       "p-1",
		State:                      "starting",
		IngressID:                  strPtrForStreamTest("ing-" + id),
		IngressParticipantIdentity: strPtrForStreamTest(lk.StreamIdentityPrefix + roomID),
		StartedAt:                  time.Now().UTC(),
	}
}

// TestStreamCountActive pins the active-streams definition used by the
// corvoicer_active_streams gauge: sessions that have not ended
// (ended_at IS NULL), the same condition GetActiveByRoom and GetByIngressID
// use. Server-side states include "starting", "stopping" and "stopped", so ended_at —
// not the state column — is the source of "active".
func TestStreamCountActive(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	participants := NewParticipantRepo(db)
	repo := NewStreamRepo(db)
	ctx := context.Background()
	insertRoomForStreamTest(t, rooms, "room-1")
	if err := participants.Create(ctx, newParticipantForTest("p-1", "room-1")); err != nil {
		t.Fatalf("create participant: %v", err)
	}

	create := func(id string) {
		t.Helper()
		if err := repo.Create(ctx, newStreamForTest(id, "room-1")); err != nil {
			t.Fatalf("create stream %s: %v", id, err)
		}
	}

	create("s1")
	create("s2")
	create("s3")
	if err := repo.End(ctx, "s3"); err != nil {
		t.Fatalf("End: %v", err)
	}

	count, err := repo.CountActive(ctx)
	if err != nil {
		t.Fatalf("CountActive: %v", err)
	}
	if count != 2 {
		t.Fatalf("CountActive = %d, want 2 (ended streams are not active)", count)
	}
}
