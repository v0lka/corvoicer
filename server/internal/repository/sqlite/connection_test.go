package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// TestOpenAppliesPragmas guards the DSN: modernc.org/sqlite applies pragmas
// only through `_pragma=` parameters — mattn-style `_journal_mode`,
// `_busy_timeout`, `_foreign_keys`, `_synchronous` are silently ignored. The
// opened connection must carry WAL, busy_timeout=5000, foreign_keys=1 and
// synchronous=NORMAL (1).
func TestOpenAppliesPragmas(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "pragmas.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	want := map[string]string{
		"journal_mode": "wal",
		"busy_timeout": "5000",
		"foreign_keys": "1",
		"synchronous":  "1",
	}
	for pragma, wantValue := range want {
		var got string
		if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatalf("PRAGMA %s: %v", pragma, err)
		}
		if got != wantValue {
			t.Errorf("PRAGMA %s = %q, want %q", pragma, got, wantValue)
		}
	}
}

// TestForeignKeysEnforced guards that foreign_keys=1 is effective: a child row
// without its parent room is rejected, and deleting a room (via DeleteExpired)
// cascades to its participants, streams and messages.
func TestForeignKeysEnforced(t *testing.T) {
	db := openMigratedDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	if err := NewParticipantRepo(db).Create(ctx, &domain.ParticipantSession{
		ParticipantSessionID: "orphan",
		RoomID:               "missing-room",
		DisplayName:          "Orphan",
		Role:                 "member",
		JoinedAt:             now,
	}); err == nil {
		t.Fatal("inserting a participant for a missing room must fail with foreign_keys=1")
	}

	rooms := NewRoomRepo(db)
	if err := rooms.Create(ctx, &domain.Room{
		RoomID:          "room-1",
		InviteTokenHash: "hash-1",
		Status:          "open",
		OwnerSessionID:  "owner-1",
		CreatedAt:       now,
		ExpiresAt:       now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := NewParticipantRepo(db).Create(ctx, &domain.ParticipantSession{
		ParticipantSessionID: "p1",
		RoomID:               "room-1",
		DisplayName:          "Alice",
		Role:                 "owner",
		JoinedAt:             now,
	}); err != nil {
		t.Fatalf("create participant: %v", err)
	}
	if err := NewStreamRepo(db).Create(ctx, &domain.StreamSession{
		StreamSessionID:      "s1",
		RoomID:               "room-1",
		ParticipantSessionID: "p1",
		State:                "starting",
		StartedAt:            now,
	}); err != nil {
		t.Fatalf("create stream: %v", err)
	}
	if err := NewMessageRepo(db).Create(ctx, &domain.ChatMessage{
		MessageID:            "m1",
		RoomID:               "room-1",
		ParticipantSessionID: "p1",
		ClientMessageID:      "client-1",
		Text:                 "hello",
		CreatedAt:            now,
	}); err != nil {
		t.Fatalf("create message: %v", err)
	}
	if _, err := db.Exec(`UPDATE rooms SET expires_at=? WHERE room_id=?`, now.Add(-time.Hour).Format(time.RFC3339), "room-1"); err != nil {
		t.Fatal(err)
	}

	if _, err := rooms.DeleteExpired(ctx); err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}

	for _, table := range []string{"participant_sessions", "stream_sessions", "chat_messages"} {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s has %d rows after room delete, want 0 (ON DELETE CASCADE)", table, count)
		}
	}
}
