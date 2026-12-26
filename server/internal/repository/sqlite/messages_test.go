package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// TestListByRoomCompositeCursorNoSameSecondSkip pins the chat-history paging
// cursor: created_at is stored at second resolution, so the before-cursor
// must compare (created_at, message_id) instead of created_at alone — a
// strict created_at < cursor comparison permanently skips messages sharing
// the boundary row's second. Two same-second siblings with a page size of 1
// must both be delivered across pages, exactly once each.
func TestListByRoomCompositeCursorNoSameSecondSkip(t *testing.T) {
	db := openMigratedDB(t)
	now := time.Now().UTC()

	if _, err := db.Exec(`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, created_at, expires_at)
		VALUES ('room-1', 'hash-1', 'open', 'owner-1', ?, ?)`, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO participant_sessions (participant_session_id, room_id, display_name, role, joined_at)
		VALUES ('p1', 'room-1', 'Alice', 'owner', ?)`, now.Format(time.RFC3339)); err != nil {
		t.Fatalf("insert participant: %v", err)
	}

	repo := NewMessageRepo(db)
	ctx := context.Background()

	// One older message plus two siblings persisted in the same wall-clock
	// second: with a page size of 1 the paging boundary necessarily falls
	// between the siblings.
	second := now.Add(-time.Minute).Truncate(time.Second)
	messages := []domain.ChatMessage{
		{MessageID: "older-1", RoomID: "room-1", ParticipantSessionID: "p1", ClientMessageID: "c-older", Text: "older", CreatedAt: second.Add(-time.Second)},
		{MessageID: "same-a", RoomID: "room-1", ParticipantSessionID: "p1", ClientMessageID: "c-a", Text: "a", CreatedAt: second},
		{MessageID: "same-b", RoomID: "room-1", ParticipantSessionID: "p1", ClientMessageID: "c-b", Text: "b", CreatedAt: second},
	}
	for i := range messages {
		if err := repo.Create(ctx, &messages[i]); err != nil {
			t.Fatalf("create message %s: %v", messages[i].MessageID, err)
		}
	}

	// First page: the newest row is a same-second sibling, so the page
	// boundary is a same-second one.
	first, err := repo.ListByRoom(ctx, "room-1", 1, "")
	if err != nil {
		t.Fatalf("ListByRoom first page: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first page length = %d, want 1", len(first))
	}
	if first[0].MessageID != "same-a" && first[0].MessageID != "same-b" {
		t.Fatalf("first page must be one of the same-second siblings, got %q", first[0].MessageID)
	}

	// Walk the remaining pages through the before cursor: no message may be
	// skipped or delivered twice.
	seen := map[string]bool{first[0].MessageID: true}
	before := first[0].MessageID
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
		page, err := repo.ListByRoom(ctx, "room-1", 1, before)
		if err != nil {
			t.Fatalf("ListByRoom after %s: %v", before, err)
		}
		if len(page) == 0 {
			break
		}
		if seen[page[0].MessageID] {
			t.Fatalf("message %s delivered twice across pages", page[0].MessageID)
		}
		seen[page[0].MessageID] = true
		before = page[0].MessageID
	}

	for _, m := range messages {
		if !seen[m.MessageID] {
			t.Fatalf("message %s was skipped by the paging cursor", m.MessageID)
		}
	}

	// An unknown cursor id resolves to no boundary row and must yield an
	// empty page, not an error.
	empty, err := repo.ListByRoom(ctx, "room-1", 10, "no-such-message")
	if err != nil {
		t.Fatalf("ListByRoom with unknown cursor: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("unknown cursor must yield an empty page, got %d rows", len(empty))
	}
}
