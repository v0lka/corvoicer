package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// TestChatHistorySequenceNoSameSecondSkip pins the chat-history paging
// cursor: created_at is stored at second resolution, so the before-cursor
// must use immutable insertion order instead of created_at alone — a
// strict created_at < cursor comparison permanently skips messages sharing
// the boundary row's second. Two same-second siblings with a page size of 1
// must both be delivered across pages, exactly once each.
func TestChatHistorySequenceNoSameSecondSkip(t *testing.T) {
	db := openMigratedDB(t)
	now := time.Now().UTC()

	if _, err := db.Exec(`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, created_at, expires_at)
		VALUES ('room-1', 'hash-1', 'open', 'owner-1', ?, ?)`, now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339)); err != nil {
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
		{MessageID: "same-z", RoomID: "room-1", ParticipantSessionID: "p1", ClientMessageID: "c-a", Text: "a", CreatedAt: second},
		{MessageID: "same-b", RoomID: "room-1", ParticipantSessionID: "p1", ClientMessageID: "c-b", Text: "b", CreatedAt: second},
	}
	for i := range messages {
		if err := repo.Create(ctx, &messages[i]); err != nil {
			t.Fatalf("create message %s: %v", messages[i].MessageID, err)
		}
	}

	// First page: the newest row is a same-second sibling, so the page
	// boundary is a same-second one.
	list := func(limit int, before string) ([]domain.ChatItem, error) {
		page, err := repo.Chat(ctx, "room-1", domain.ChatCommand{Session: "p1", Action: "history", Limit: limit, Before: before})
		return page.Messages, err
	}
	first, err := list(1, "")
	if err != nil {
		t.Fatalf("ChatHistory first page: %v", err)
	}
	if len(first) != 1 {
		t.Fatalf("first page length = %d, want 1", len(first))
	}
	if first[0].ID != "same-b" || first[0].Sequence != 3 {
		t.Fatal("history is not in insertion order")
	}

	for _, action := range []string{"edit", "react", "search", "context", "history"} {
		cmd := domain.ChatCommand{Session: "p1", Action: action, ID: "same-z", Limit: 10, Text: "a", Emoji: "👍", Enabled: new(true)}
		if action == "search" {
			cmd.Text = ""
		}
		page, err := repo.Chat(ctx, "room-1", cmd)
		if err != nil {
			t.Fatal(err)
		}
		if action == "edit" || action == "react" {
			continue
		}
		if len(page.Messages) != 3 || page.Messages[0].ID != "same-b" || page.Messages[1].ID != "same-z" || page.Messages[1].Sequence != 2 {
			t.Fatalf("%s changed order", action)
		}
	}
	// Walk the remaining pages through the before cursor: no message may be
	// skipped or delivered twice.
	seen := map[string]bool{first[0].ID: true}
	before := first[0].ID
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
		page, err := list(1, before)
		if err != nil {
			t.Fatalf("ChatHistory after %s: %v", before, err)
		}
		if len(page) == 0 {
			break
		}
		if seen[page[0].ID] {
			t.Fatalf("message %s delivered twice across pages", page[0].ID)
		}
		seen[page[0].ID] = true
		before = page[0].ID
	}

	for _, m := range messages {
		if !seen[m.MessageID] {
			t.Fatalf("message %s was skipped by the paging cursor", m.MessageID)
		}
	}

	// An unknown cursor id resolves to no boundary row and must yield an
	// empty page, not an error.
	empty, err := list(10, "no-such-message")
	if err != nil {
		t.Fatalf("ChatHistory with unknown cursor: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("unknown cursor must yield an empty page, got %d rows", len(empty))
	}
}

func TestChatOrderUpgrade(t *testing.T) {
	ctx := t.Context()
	db, err := Open(t.TempDir() + "/upgrade.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	migrations := loadTestMigrations(t)
	check(RunMigrations(db, migrations[:8]))
	rooms := NewRoomRepo(db)
	insertRoomForStreamTest(t, rooms, "room-1")
	insertOwnerForSlot(t, rooms, "room-1")
	for _, id := range []string{"z", "a"} {
		_, err = db.Exec(`INSERT INTO chat_messages(message_id,room_id,participant_session_id,client_message_id,text,created_at)
 VALUES(?,'room-1','owner-1',?,'example','2026-01-01T00:00:00Z')`, id, id)
		check(err)
	}
	_, err = db.Exec("UPDATE chat_messages SET revision=3 WHERE message_id='z'")
	check(err)
	_, err = db.Exec("UPDATE rooms SET chat_revision=3")
	check(err)
	check(RunMigrations(db, migrations))
	check(RunMigrations(db, migrations))
	repo := NewMessageRepo(db)
	check(repo.Create(ctx, &domain.ChatMessage{MessageID: "b", RoomID: "room-1", ParticipantSessionID: "owner-1", ClientMessageID: "c", Text: "example", ReplyTo: "a", CreatedAt: time.Now()}))
	page, err := repo.Chat(ctx, "room-1", domain.ChatCommand{Session: "owner-1", Action: "history", Limit: 10})
	check(err)
	if len(page.Messages) != 3 || page.Messages[0].Sequence != 4 || page.Messages[1].ID != "a" || page.Messages[2].ID != "z" || page.Messages[2].Revision != 3 {
		t.Fatal("order or revision lost on upgrade")
	}
}
