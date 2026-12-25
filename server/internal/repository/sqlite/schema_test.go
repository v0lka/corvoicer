package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// testMigrationsDir is the embedded-migration directory relative to this package.
const testMigrationsDir = "../../../cmd/server/migrations"

func loadTestMigrations(t *testing.T) []NamedMigration {
	t.Helper()
	entries, err := os.ReadDir(testMigrationsDir)
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	var migrations []NamedMigration
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(testMigrationsDir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		prefix, rest, ok := strings.Cut(strings.TrimSuffix(e.Name(), ".sql"), "_")
		if !ok {
			t.Fatalf("migration file %q does not follow NNN_name.sql", e.Name())
		}
		version, err := strconv.Atoi(prefix)
		if err != nil {
			t.Fatalf("migration file %q has non-numeric version: %v", e.Name(), err)
		}
		migrations = append(migrations, NamedMigration{Version: version, Name: rest, SQL: string(data)})
	}
	if len(migrations) == 0 {
		t.Fatal("no migrations found")
	}
	return migrations
}

func openMigratedDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := RunMigrations(db, loadTestMigrations(t)); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	return db
}

func tableColumns(t *testing.T, db *sql.DB, table string) map[string]string {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()

	cols := map[string]string{}
	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		cols[name] = colType
	}
	return cols
}

func TestSchemaMatchesContract(t *testing.T) {
	db := openMigratedDB(t)

	expected := map[string][]string{
		"rooms": {
			"room_id", "invite_token_hash", "status", "owner_session_id",
			"active_stream_session_id", "created_at", "expires_at",
		},
		"participant_sessions": {
			"participant_session_id", "room_id", "display_name", "role",
			"joined_at", "left_at", "muted_by_owner", "kicked",
		},
		"stream_sessions": {
			"stream_session_id", "room_id", "participant_session_id", "state",
			"ingress_id", "ingress_participant_identity", "started_at", "ended_at",
		},
		"chat_messages": {
			"message_id", "room_id", "participant_session_id", "client_message_id",
			"text", "created_at",
		},
	}

	for table, wantCols := range expected {
		got := tableColumns(t, db, table)
		want := map[string]bool{}
		for _, c := range wantCols {
			want[c] = true
		}
		for c := range want {
			if _, ok := got[c]; !ok {
				t.Errorf("table %s is missing column %s", table, c)
			}
		}
		for c := range got {
			if !want[c] {
				t.Errorf("table %s has unexpected column %s", table, c)
			}
		}
	}
}

func TestMigrationsRecorded(t *testing.T) {
	db := openMigratedDB(t)
	migrations := loadTestMigrations(t)

	rows, err := db.Query("SELECT version, applied_at FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	defer rows.Close()

	var got []int
	for rows.Next() {
		var (
			version   int
			appliedAt string
		)
		if err := rows.Scan(&version, &appliedAt); err != nil {
			t.Fatalf("scan schema_migrations: %v", err)
		}
		if appliedAt == "" {
			t.Errorf("migration %d has an empty applied_at", version)
		}
		got = append(got, version)
	}

	var want []int
	for _, m := range migrations {
		want = append(want, m.Version)
	}
	sort.Ints(want)

	if len(got) != len(want) {
		t.Fatalf("recorded migrations = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("recorded migrations = %v, want %v", got, want)
		}
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	db := openMigratedDB(t)
	if err := RunMigrations(db, loadTestMigrations(t)); err != nil {
		t.Fatalf("second RunMigrations must be a no-op, got %v", err)
	}
}

// TestMigration002PreservesDataUnderForeignKeys guards the table-rebuild
// migration (002) on a database that already holds rows and runs with
// foreign_keys=1: copying into stream_sessions_new, dropping the old table and
// renaming must keep the rows, and foreign key enforcement must stay active
// afterwards.
func TestMigration002PreservesDataUnderForeignKeys(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	var v1, rest []NamedMigration
	for _, m := range loadTestMigrations(t) {
		if m.Version == 1 {
			v1 = append(v1, m)
		} else {
			rest = append(rest, m)
		}
	}
	if err := RunMigrations(db, v1); err != nil {
		t.Fatalf("RunMigrations(v1): %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, stmt := range []string{
		`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, created_at, expires_at)
		 VALUES ('room-1', 'hash-1', 'open', 'owner-1', '` + now + `', '` + now + `')`,
		`INSERT INTO participant_sessions (participant_session_id, room_id, display_name, role, joined_at)
		 VALUES ('p1', 'room-1', 'Alice', 'owner', '` + now + `')`,
		`INSERT INTO stream_sessions (stream_session_id, room_id, participant_session_id, source_kind, source_ref, include_system_audio, state, started_at)
		 VALUES ('s1', 'room-1', 'p1', 'game', 'ref-1', 0, 'live', '` + now + `')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed v1 data: %v", err)
		}
	}

	if err := RunMigrations(db, rest); err != nil {
		t.Fatalf("RunMigrations(v2+): %v", err)
	}

	stream, err := NewStreamRepo(db).GetByID(context.Background(), "s1")
	if err != nil {
		t.Fatalf("GetByID after rebuild: %v", err)
	}
	if stream.RoomID != "room-1" || stream.ParticipantSessionID != "p1" || stream.State != "live" {
		t.Fatalf("rebuilt stream row = %+v, want room-1/p1/live", stream)
	}

	if err := NewParticipantRepo(db).Create(context.Background(), &domain.ParticipantSession{
		ParticipantSessionID: "orphan",
		RoomID:               "missing-room",
		DisplayName:          "Orphan",
		Role:                 "member",
		JoinedAt:             time.Now().UTC(),
	}); err == nil {
		t.Fatal("foreign keys must stay enforced after the rebuild migration")
	}
}

func TestSchemaIndexes(t *testing.T) {
	db := openMigratedDB(t)

	want := []string{
		"idx_rooms_expires", "idx_rooms_status", "idx_participants_room",
		"idx_streams_room", "idx_messages_room_time", "idx_messages_retention",
	}
	for _, name := range want {
		var count int
		err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?", name).Scan(&count)
		if err != nil {
			t.Fatalf("query index %s: %v", name, err)
		}
		if count != 1 {
			t.Errorf("expected index %s to exist", name)
		}
	}
}

func TestMutedByOwnerDefaultsToZero(t *testing.T) {
	db := openMigratedDB(t)

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, created_at, expires_at)
		VALUES ('room-1', 'hash-1', 'open', 'owner-1', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO participant_sessions (participant_session_id, room_id, display_name, role, joined_at)
		VALUES ('p1', 'room-1', 'Bob', 'member', ?)`, now); err != nil {
		t.Fatalf("insert participant: %v", err)
	}

	var muted int
	if err := db.QueryRow(`SELECT muted_by_owner FROM participant_sessions WHERE participant_session_id='p1'`).Scan(&muted); err != nil {
		t.Fatalf("select muted_by_owner: %v", err)
	}
	if muted != 0 {
		t.Fatalf("muted_by_owner default = %d, want 0", muted)
	}
}

// TestKickedDefaultsToZero guards migration 004: a fresh participant row is not
// kicked, so no existing join path has to set the column explicitly.
func TestKickedDefaultsToZero(t *testing.T) {
	db := openMigratedDB(t)

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, created_at, expires_at)
		VALUES ('room-1', 'hash-1', 'open', 'owner-1', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO participant_sessions (participant_session_id, room_id, display_name, role, joined_at)
		VALUES ('p1', 'room-1', 'Bob', 'member', ?)`, now); err != nil {
		t.Fatalf("insert participant: %v", err)
	}

	var kicked int
	if err := db.QueryRow(`SELECT kicked FROM participant_sessions WHERE participant_session_id='p1'`).Scan(&kicked); err != nil {
		t.Fatalf("select kicked: %v", err)
	}
	if kicked != 0 {
		t.Fatalf("kicked default = %d, want 0", kicked)
	}
}

func TestChatMessageUniquePerRoom(t *testing.T) {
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
	msg := &domain.ChatMessage{
		MessageID:            "m1",
		RoomID:               "room-1",
		ParticipantSessionID: "p1",
		ClientMessageID:      "client-1",
		Text:                 "hello",
		CreatedAt:            now,
	}
	if err := repo.Create(context.Background(), msg); err != nil {
		t.Fatalf("first Create: %v", err)
	}

	dup := *msg
	dup.MessageID = "m2"
	if err := repo.Create(context.Background(), &dup); !errors.Is(err, domain.ErrMessageDuplicate) {
		t.Fatalf("duplicate client_message_id: expected ErrMessageDuplicate, got %v", err)
	}
}
