package sqlite

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func newParticipantForTest(id, roomID string) *domain.ParticipantSession {
	return &domain.ParticipantSession{
		ParticipantSessionID: id,
		RoomID:               roomID,
		DisplayName:          "User " + id,
		Role:                 "member",
		JoinedAt:             time.Now().UTC(),
	}
}

// TestCreateIfCapacityConcurrentLimit guards the atomic join path: with a cap
// of 3 and 10 concurrent joiners, exactly 3 insert, 7 get ErrRoomFull, and the
// room never holds more than 3 active participants.
func TestCreateIfCapacityConcurrentLimit(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)

	const (
		limit   = 3
		callers = 10
	)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		successes int
		full      int
		other     []error
	)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			p := newParticipantForTest(fmt.Sprintf("p-%d", i), "room-1")
			err := repo.CreateIfCapacity(context.Background(), p, limit)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, domain.ErrRoomFull):
				full++
			default:
				other = append(other, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if len(other) != 0 {
		t.Fatalf("unexpected errors from concurrent CreateIfCapacity: %v", other)
	}
	if successes != limit {
		t.Fatalf("successful inserts = %d, want %d", successes, limit)
	}
	if full != callers-limit {
		t.Fatalf("ErrRoomFull results = %d, want %d", full, callers-limit)
	}

	active, err := repo.ListActiveByRoom(context.Background(), "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != limit {
		t.Fatalf("active participants = %d, want %d (cap must never be exceeded)", len(active), limit)
	}
}

// TestCreateIfCapacityMultiConnNeverExceedsCap runs the same race with a wider
// connection pool so transactions actually overlap instead of queueing on the
// single pooled connection. Contending writers surface either as
// domain.ErrRoomFull or, if the busy_timeout expires, as a driver SQLITE_BUSY;
// either way admission is safe: at most `limit` inserts succeed and the room
// holds exactly those successful sessions.
func TestCreateIfCapacityMultiConnNeverExceedsCap(t *testing.T) {
	db := openMigratedDB(t)
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(5)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)

	const (
		limit   = 3
		callers = 10
	)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		successes int
		full      int
		busy      int
		other     []error
	)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			p := newParticipantForTest(fmt.Sprintf("mc-%d", i), "room-1")
			err := repo.CreateIfCapacity(context.Background(), p, limit)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, domain.ErrRoomFull):
				full++
			case strings.Contains(err.Error(), "SQLITE_BUSY"):
				busy++
			default:
				other = append(other, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if len(other) != 0 {
		t.Fatalf("unexpected errors from concurrent CreateIfCapacity: %v", other)
	}
	if successes > limit {
		t.Fatalf("successful inserts = %d, must not exceed the cap %d", successes, limit)
	}
	if successes+full+busy != callers {
		t.Fatalf("outcomes sum = %d (success=%d full=%d busy=%d), want %d",
			successes+full+busy, successes, full, busy, callers)
	}

	active, err := repo.ListActiveByRoom(context.Background(), "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != successes {
		t.Fatalf("active participants = %d, want %d (only successful inserts are persisted)", len(active), successes)
	}
}

// TestCreateIfCapacityEnforcesSixteen guards the production cap: 16 joiners
// fill the room, the 17th is rejected with ErrRoomFull and nothing is inserted.
func TestCreateIfCapacityEnforcesSixteen(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	const limit = 16
	for i := 0; i < limit; i++ {
		p := newParticipantForTest(fmt.Sprintf("p-%d", i), "room-1")
		if err := repo.CreateIfCapacity(ctx, p, limit); err != nil {
			t.Fatalf("joiner %d below cap: %v", i, err)
		}
	}

	extra := newParticipantForTest("p-16", "room-1")
	if err := repo.CreateIfCapacity(ctx, extra, limit); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("17th joiner: expected ErrRoomFull, got %v", err)
	}
	if _, err := repo.GetByID(ctx, "p-16"); !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("rejected joiner must not be persisted, GetByID returned %v", err)
	}

	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != limit {
		t.Fatalf("active participants = %d, want %d", len(active), limit)
	}
}

// TestCreateIfCapacityRejectsAtCap proves the check is count-based: an insert
// at exactly the cap size is rejected without touching the table.
func TestCreateIfCapacityRejectsAtCap(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-0", "room-1"), 1); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-1", "room-1"), 1); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("second insert at cap 1: expected ErrRoomFull, got %v", err)
	}

	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != 1 {
		t.Fatalf("active participants = %d, want 1", len(active))
	}
}

// TestCreateIfCapacityIgnoresLeftParticipants guards that capacity counts only
// active rows (left_at IS NULL): a participant who left frees a slot.
func TestCreateIfCapacityIgnoresLeftParticipants(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	const limit = 2
	for i := 0; i < limit; i++ {
		if err := repo.CreateIfCapacity(ctx, newParticipantForTest(fmt.Sprintf("p-%d", i), "room-1"), limit); err != nil {
			t.Fatalf("joiner %d: %v", i, err)
		}
	}
	if err := repo.SetLeftAt(ctx, "p-0"); err != nil {
		t.Fatalf("SetLeftAt: %v", err)
	}

	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-new", "room-1"), limit); err != nil {
		t.Fatalf("insert after a participant left: %v", err)
	}

	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != limit {
		t.Fatalf("active participants = %d, want %d", len(active), limit)
	}
}

// TestCreateIfCapacityScopedToRoom guards that another room's participants do
// not consume this room's capacity.
func TestCreateIfCapacityScopedToRoom(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	insertRoomForStreamTest(t, rooms, "room-1")
	insertRoomForStreamTest(t, rooms, "room-2")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("a-0", "room-1"), 1); err != nil {
		t.Fatalf("room-1 insert: %v", err)
	}
	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("b-0", "room-2"), 1); err != nil {
		t.Fatalf("room-2 must have its own capacity, got %v", err)
	}
}

// TestClearLeftAtIfCapacityReactivatesBelowCap guards the normal rejoin path:
// a left participant is reactivated when the room has a free active slot.
func TestClearLeftAtIfCapacityReactivatesBelowCap(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-0", "room-1"), 2); err != nil {
		t.Fatalf("insert p-0: %v", err)
	}
	if err := repo.SetLeftAt(ctx, "p-0"); err != nil {
		t.Fatalf("SetLeftAt: %v", err)
	}

	if err := repo.ClearLeftAtIfCapacity(ctx, "p-0", 2); err != nil {
		t.Fatalf("ClearLeftAtIfCapacity below cap: %v", err)
	}
	p, err := repo.GetByID(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if p.LeftAt != nil {
		t.Fatalf("expected left_at to be cleared, got %v", *p.LeftAt)
	}
}

// TestClearLeftAtIfCapacityEnforcesCap guards finding #3: a rejoin cannot push
// a room past the active-participant cap.
func TestClearLeftAtIfCapacityEnforcesCap(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	const limit = 2
	for i := 0; i < limit; i++ {
		if err := repo.CreateIfCapacity(ctx, newParticipantForTest(fmt.Sprintf("p-%d", i), "room-1"), limit); err != nil {
			t.Fatalf("insert p-%d: %v", i, err)
		}
	}
	if err := repo.SetLeftAt(ctx, "p-0"); err != nil {
		t.Fatalf("SetLeftAt: %v", err)
	}
	// A new joiner takes the freed slot, bringing the room back to the cap.
	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-2", "room-1"), limit); err != nil {
		t.Fatalf("insert p-2 after p-0 left: %v", err)
	}

	if err := repo.ClearLeftAtIfCapacity(ctx, "p-0", limit); !errors.Is(err, domain.ErrRoomFull) {
		t.Fatalf("rejoin at cap: expected ErrRoomFull, got %v", err)
	}
	p, err := repo.GetByID(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if p.LeftAt == nil {
		t.Fatal("a rejected rejoin must leave left_at unchanged")
	}
	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != limit {
		t.Fatalf("active participants = %d, want %d", len(active), limit)
	}
}

// TestClearLeftAtIfCapacityIdempotentWhenActive guards that rejoining an
// already-active participant succeeds even at the cap (it must not be counted
// twice).
func TestClearLeftAtIfCapacityIdempotentWhenActive(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.CreateIfCapacity(ctx, newParticipantForTest("p-0", "room-1"), 1); err != nil {
		t.Fatalf("insert p-0: %v", err)
	}
	if err := repo.ClearLeftAtIfCapacity(ctx, "p-0", 1); err != nil {
		t.Fatalf("idempotent rejoin at cap: %v", err)
	}
}

func TestClearLeftAtIfCapacityUnknownParticipant(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)

	if err := repo.ClearLeftAtIfCapacity(context.Background(), "missing", 16); !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("expected ErrParticipantNotFound, got %v", err)
	}
}

// TestClearLeftAtIfCapacityConcurrentLimit guards the atomicity of rejoin
// admission: two left participants racing for a single free slot yield exactly
// one reactivation and one ErrRoomFull.
func TestClearLeftAtIfCapacityConcurrentLimit(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	for _, id := range []string{"p-0", "p-1"} {
		if err := repo.CreateIfCapacity(ctx, newParticipantForTest(id, "room-1"), 2); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
		if err := repo.SetLeftAt(ctx, id); err != nil {
			t.Fatalf("SetLeftAt %s: %v", id, err)
		}
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		successes int
		full      int
		other     []error
	)
	start := make(chan struct{})
	for _, id := range []string{"p-0", "p-1"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			err := repo.ClearLeftAtIfCapacity(ctx, id, 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, domain.ErrRoomFull):
				full++
			default:
				other = append(other, err)
			}
		}(id)
	}
	close(start)
	wg.Wait()

	if len(other) != 0 {
		t.Fatalf("unexpected errors from concurrent ClearLeftAtIfCapacity: %v", other)
	}
	if successes != 1 || full != 1 {
		t.Fatalf("outcomes: successes=%d full=%d, want 1 and 1", successes, full)
	}
	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != 1 {
		t.Fatalf("active participants = %d, want 1 (rejoin must not exceed the cap)", len(active))
	}
}

// TestParticipantCountActive pins the active-participants definition used by
// the corvoicer_active_participants gauge: sessions that have not left, across
// all rooms.
func TestParticipantCountActive(t *testing.T) {
	db := openMigratedDB(t)
	rooms := NewRoomRepo(db)
	repo := NewParticipantRepo(db)
	insertRoomForStreamTest(t, rooms, "room-1")
	insertRoomForStreamTest(t, rooms, "room-2")
	ctx := context.Background()

	join := func(id, roomID string) {
		t.Helper()
		if err := repo.Create(ctx, newParticipantForTest(id, roomID)); err != nil {
			t.Fatalf("create participant %s: %v", id, err)
		}
	}

	join("p1", "room-1")
	join("p2", "room-1")
	join("p3", "room-2")
	join("p4", "room-1")
	if err := repo.SetLeftAt(ctx, "p4"); err != nil {
		t.Fatalf("SetLeftAt: %v", err)
	}

	count, err := repo.CountActive(ctx)
	if err != nil {
		t.Fatalf("CountActive: %v", err)
	}
	if count != 3 {
		t.Fatalf("CountActive = %d, want 3 (left participants are not active)", count)
	}
}

// TestKickSetsKickedAndLeftAt pins the Kick statement: it sets both kicked=1
// and left_at in one write, removing the session from the active set.
func TestKickSetsKickedAndLeftAt(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.Create(ctx, newParticipantForTest("p-0", "room-1")); err != nil {
		t.Fatalf("create p-0: %v", err)
	}
	if err := repo.Kick(ctx, "p-0"); err != nil {
		t.Fatalf("Kick: %v", err)
	}

	p, err := repo.GetByID(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if !p.Kicked {
		t.Fatal("Kick must set kicked = 1")
	}
	if p.LeftAt == nil {
		t.Fatal("Kick must set left_at")
	}

	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("a kicked participant must not be listed active, got %d", len(active))
	}
}

// TestSetLeftAtDoesNotKick guards that a normal leave is not mistaken for a
// kick: only Kick sets the kicked flag.
func TestSetLeftAtDoesNotKick(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.Create(ctx, newParticipantForTest("p-0", "room-1")); err != nil {
		t.Fatalf("create p-0: %v", err)
	}
	if err := repo.SetLeftAt(ctx, "p-0"); err != nil {
		t.Fatalf("SetLeftAt: %v", err)
	}

	p, err := repo.GetByID(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if p.Kicked {
		t.Fatal("a normal leave must not set kicked = 1")
	}
}

// TestClearLeftAtIfCapacityRejectsKicked guards the rejoin invariant: a kicked
// session is never reactivated by ClearLeftAtIfCapacity, even with free
// capacity.
func TestClearLeftAtIfCapacityRejectsKicked(t *testing.T) {
	db := openMigratedDB(t)
	insertRoomForStreamTest(t, NewRoomRepo(db), "room-1")
	repo := NewParticipantRepo(db)
	ctx := context.Background()

	if err := repo.Create(ctx, newParticipantForTest("p-0", "room-1")); err != nil {
		t.Fatalf("create p-0: %v", err)
	}
	if err := repo.Kick(ctx, "p-0"); err != nil {
		t.Fatalf("Kick: %v", err)
	}

	if err := repo.ClearLeftAtIfCapacity(ctx, "p-0", 16); !errors.Is(err, domain.ErrParticipantKicked) {
		t.Fatalf("rejoin of a kicked session: expected ErrParticipantKicked, got %v", err)
	}
	p, err := repo.GetByID(ctx, "p-0")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if p.LeftAt == nil {
		t.Fatal("a rejected rejoin must leave left_at set")
	}
	if !p.Kicked {
		t.Fatal("kicked must stay set")
	}
	active, err := repo.ListActiveByRoom(ctx, "room-1")
	if err != nil {
		t.Fatalf("ListActiveByRoom: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("a kicked session must stay inactive, got %d active", len(active))
	}
}
