package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type ParticipantRepo struct {
	db *sql.DB
}

func NewParticipantRepo(db *sql.DB) *ParticipantRepo {
	return &ParticipantRepo{db: db}
}

const insertParticipantSQL = `INSERT INTO participant_sessions (participant_session_id, room_id, display_name, role, muted_by_owner, joined_at,public_id)
		 VALUES (?, ?, ?, ?, ?, ?,coalesce(nullif(?,''),'p_' || lower(hex(randomblob(16)))))`

func (r *ParticipantRepo) Create(ctx context.Context, p *domain.ParticipantSession) error {
	_, err := r.db.ExecContext(ctx, insertParticipantSQL,
		p.ParticipantSessionID,
		p.RoomID,
		p.DisplayName,
		p.Role,
		p.MutedByOwner,
		p.JoinedAt.UTC().Format(time.RFC3339), p.PublicID,
	)
	if err != nil {
		return fmt.Errorf("insert participant: %w", err)
	}
	return nil
}

// CreateIfCapacity atomically enforces the room's active-participant cap. The
// check and the insert run in one transaction that begins with BEGIN IMMEDIATE
// (DSN _txlock=immediate), so concurrent joiners are serialized on the write
// lock and cannot both observe the same free slot: the active count
// (left_at IS NULL) is re-read under the lock, and a room at or above
// maxActive rolls back with domain.ErrRoomFull and inserts nothing.
func (r *ParticipantRepo) CreateIfCapacity(ctx context.Context, p *domain.ParticipantSession, maxActive int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin participant transaction: %w", err)
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM participant_sessions WHERE room_id = ? AND left_at IS NULL`,
		p.RoomID).Scan(&count); err != nil {
		return fmt.Errorf("count active participants: %w", err)
	}
	if count >= maxActive {
		return domain.ErrRoomFull
	}

	if _, err := tx.ExecContext(ctx, insertParticipantSQL,
		p.ParticipantSessionID,
		p.RoomID,
		p.DisplayName,
		p.Role,
		p.MutedByOwner,
		p.JoinedAt.UTC().Format(time.RFC3339), p.PublicID,
	); err != nil {
		return fmt.Errorf("insert participant: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit participant: %w", err)
	}
	return nil
}

func (r *ParticipantRepo) GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	var p domain.ParticipantSession
	var joinedAt string
	var leftAt sql.NullString

	err := r.db.QueryRowContext(ctx,
		`SELECT public_id, participant_session_id, room_id, display_name, role, muted_by_owner, kicked, joined_at, left_at
		 FROM participant_sessions WHERE participant_session_id = ?`, id).Scan(
		&p.PublicID, &p.ParticipantSessionID,
		&p.RoomID,
		&p.DisplayName,
		&p.Role,
		&p.MutedByOwner,
		&p.Kicked,
		&joinedAt,
		&leftAt,
	)
	if err == sql.ErrNoRows {
		return nil, domain.ErrParticipantNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan participant: %w", err)
	}

	p.JoinedAt, err = time.Parse(time.RFC3339, joinedAt)
	if err != nil {
		return nil, fmt.Errorf("parse joined_at: %w", err)
	}
	if leftAt.Valid {
		t, err := time.Parse(time.RFC3339, leftAt.String)
		if err != nil {
			return nil, fmt.Errorf("parse left_at: %w", err)
		}
		p.LeftAt = &t
	}

	return &p, nil
}

func (r *ParticipantRepo) SetLeftAt(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE participant_sessions SET left_at = ? WHERE participant_session_id = ?`,
		time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return fmt.Errorf("set left_at: %w", err)
	}
	return nil
}

// Kick marks a participant as kicked and sets left_at in one statement: the
// row leaves the active set (left_at IS NOT NULL) and is permanently barred
// from rejoining (kicked = 1). An unknown id is a no-op success at the SQL
// level; the service verifies the target exists before calling Kick.
func (r *ParticipantRepo) Kick(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE participant_sessions SET left_at = ?, kicked = 1 WHERE participant_session_id = ?`,
		time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return fmt.Errorf("kick participant: %w", err)
	}
	return nil
}

// ClearLeftAtIfCapacity atomically reactivates a left participant (clears
// left_at) only when the room has fewer than maxActive active participants.
// Like CreateIfCapacity it runs in one transaction that begins with BEGIN
// IMMEDIATE (DSN _txlock=immediate), so concurrent rejoins and joins are
// serialized on the write lock and cannot push the room past the cap. An
// already-active participant is an idempotent success without a write; a room
// at or above maxActive returns domain.ErrRoomFull and leaves left_at
// unchanged.
func (r *ParticipantRepo) ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin participant transaction: %w", err)
	}
	defer tx.Rollback()

	var roomID string
	var leftAt sql.NullString
	var kicked bool
	err = tx.QueryRowContext(ctx,
		`SELECT room_id, left_at, kicked FROM participant_sessions WHERE participant_session_id = ?`,
		id).Scan(&roomID, &leftAt, &kicked)
	if err == sql.ErrNoRows {
		return domain.ErrParticipantNotFound
	}
	if err != nil {
		return fmt.Errorf("load participant: %w", err)
	}

	// A kicked participant is permanently barred from rejoining: a new session
	// must be created through JoinRoom with the invite token instead.
	if kicked {
		return domain.ErrParticipantKicked
	}

	// Already active: idempotent rejoin, must not consume capacity twice.
	if !leftAt.Valid {
		return nil
	}

	var count int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM participant_sessions WHERE room_id = ? AND left_at IS NULL`,
		roomID).Scan(&count); err != nil {
		return fmt.Errorf("count active participants: %w", err)
	}
	if count >= maxActive {
		return domain.ErrRoomFull
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE participant_sessions SET left_at = NULL WHERE participant_session_id = ?`,
		id); err != nil {
		return fmt.Errorf("clear left_at: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit participant: %w", err)
	}
	return nil
}

func (r *ParticipantRepo) SetMutedByOwner(ctx context.Context, participantSessionID string, muted bool) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE participant_sessions SET muted_by_owner = ? WHERE participant_session_id = ?`,
		muted, participantSessionID)
	if err != nil {
		return fmt.Errorf("set muted_by_owner: %w", err)
	}
	return nil
}

// CountActive returns the number of participant sessions that have not left
// (left_at IS NULL) across all rooms — the same active condition the
// per-room capacity checks use, without the room_id filter.
func (r *ParticipantRepo) CountActive(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM participant_sessions WHERE left_at IS NULL`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active participants: %w", err)
	}
	return count, nil
}

func (r *ParticipantRepo) ListActiveByRoom(ctx context.Context, roomID string) ([]domain.ParticipantSession, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT public_id, participant_session_id, room_id, display_name, role, muted_by_owner, kicked, joined_at, left_at
		 FROM participant_sessions WHERE room_id = ? AND left_at IS NULL
		 ORDER BY joined_at ASC`, roomID)
	if err != nil {
		return nil, fmt.Errorf("list active participants: %w", err)
	}
	defer rows.Close()

	var result []domain.ParticipantSession
	for rows.Next() {
		var p domain.ParticipantSession
		var joinedAt string
		var leftAt sql.NullString
		if err := rows.Scan(&p.PublicID, &p.ParticipantSessionID, &p.RoomID, &p.DisplayName, &p.Role, &p.MutedByOwner, &p.Kicked, &joinedAt, &leftAt); err != nil {
			return nil, fmt.Errorf("scan participant row: %w", err)
		}
		p.JoinedAt, err = time.Parse(time.RFC3339, joinedAt)
		if err != nil {
			return nil, fmt.Errorf("parse joined_at in list: %w", err)
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (r *ParticipantRepo) GetByPublicID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	var key string
	err := r.db.QueryRowContext(ctx, `SELECT participant_session_id FROM participant_sessions WHERE public_id=?`, id).Scan(&key)
	if err == sql.ErrNoRows {
		return nil, domain.ErrParticipantNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("resolve participant: %w", err)
	}
	return r.GetByID(ctx, key)
}
