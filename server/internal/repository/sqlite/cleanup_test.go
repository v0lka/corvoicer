package sqlite

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// TestRunOnceReturnsCleanupStats pins the CleanupStats contract the cleanup
// metrics consume: rows deleted per step, and one error increment per failed
// step.
func TestRunOnceReturnsCleanupStats(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	participants := NewParticipantRepo(db)
	messages := NewMessageRepo(db)
	runner := NewCleanupRunner(rooms, messages)
	ctx := context.Background()
	now := time.Now().UTC()

	// An expired open room: deleted by the pass.
	if err := rooms.Create(ctx, &domain.Room{
		RoomID:          "gone",
		InviteTokenHash: "hash-gone",
		Status:          "open",
		OwnerSessionID:  "owner-1",
		CreatedAt:       now.Add(-2 * time.Hour),
		ExpiresAt:       now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("create expired room: %v", err)
	}

	// A surviving room holding one message past retention and one fresh
	// message: only the old message is deleted.
	if err := rooms.Create(ctx, &domain.Room{
		RoomID:          "keep",
		InviteTokenHash: "hash-keep",
		Status:          "open",
		OwnerSessionID:  "owner-1",
		CreatedAt:       now,
		ExpiresAt:       now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("create surviving room: %v", err)
	}
	if err := participants.Create(ctx, newParticipantForTest("p1", "keep")); err != nil {
		t.Fatalf("create participant: %v", err)
	}
	old := &domain.ChatMessage{
		MessageID:            "m-old",
		RoomID:               "keep",
		ParticipantSessionID: "p1",
		ClientMessageID:      "c-old",
		Text:                 "past retention",
		CreatedAt:            now.AddDate(0, 0, -40),
	}
	fresh := &domain.ChatMessage{
		MessageID:            "m-fresh",
		RoomID:               "keep",
		ParticipantSessionID: "p1",
		ClientMessageID:      "c-fresh",
		Text:                 "inside retention",
		CreatedAt:            now,
	}
	for _, m := range []*domain.ChatMessage{old, fresh} {
		if err := messages.Create(ctx, m); err != nil {
			t.Fatalf("create message %s: %v", m.MessageID, err)
		}
	}

	stats := runner.RunOnce(ctx, 30)

	if stats.DeletedRooms != 1 {
		t.Errorf("DeletedRooms = %d, want 1", stats.DeletedRooms)
	}
	if stats.DeletedMessages != 1 {
		t.Errorf("DeletedMessages = %d, want 1 (only the message past retention)", stats.DeletedMessages)
	}
	if stats.RoomErrors != 0 {
		t.Errorf("RoomErrors = %d, want 0", stats.RoomErrors)
	}
	if stats.MessageErrors != 0 {
		t.Errorf("MessageErrors = %d, want 0", stats.MessageErrors)
	}
}

// TestRunOnceReportsFailedSteps pins the error half of CleanupStats: a failed
// step contributes an error increment and zero deleted rows.
func TestRunOnceReportsFailedSteps(t *testing.T) {
	db := openMigratedDB(t)
	runner := NewCleanupRunner(NewRoomRepo(db), NewMessageRepo(db))

	// A closed database fails both steps.
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	stats := runner.RunOnce(context.Background(), 30)

	if stats.DeletedRooms != 0 || stats.DeletedMessages != 0 {
		t.Errorf("deleted rows after failure = %d/%d, want 0/0", stats.DeletedRooms, stats.DeletedMessages)
	}
	if stats.RoomErrors != 1 {
		t.Errorf("RoomErrors = %d, want 1", stats.RoomErrors)
	}
	if stats.MessageErrors != 1 {
		t.Errorf("MessageErrors = %d, want 1", stats.MessageErrors)
	}
}

// TestStartReportsStatsEachPass pins the reporter wiring: Start hands every
// pass's stats to the callback.
func TestStartReportsStatsEachPass(t *testing.T) {
	db := openMigratedDB(t)
	runner := NewCleanupRunner(NewRoomRepo(db), NewMessageRepo(db))

	var mu sync.Mutex
	reported := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Start(ctx, 5*time.Millisecond, 30, func(CleanupStats) {
		mu.Lock()
		reported++
		mu.Unlock()
	})

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := reported
		mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reporter called %d times, want >= 2", n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestStartAllowsNilReporter keeps the reporter optional: a nil callback
// must not panic.
func TestStartAllowsNilReporter(t *testing.T) {
	db := openMigratedDB(t)
	runner := NewCleanupRunner(NewRoomRepo(db), NewMessageRepo(db))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runner.Start(ctx, 5*time.Millisecond, 30, nil)

	time.Sleep(20 * time.Millisecond) // at least one tick with a nil reporter
	cancel()
	time.Sleep(20 * time.Millisecond) // let the goroutine observe ctx.Done
}
