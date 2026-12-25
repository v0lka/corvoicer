package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type RoomRepo struct {
	db *sql.DB
}

func NewRoomRepo(db *sql.DB) *RoomRepo {
	return &RoomRepo{db: db}
}

func (r *RoomRepo) Create(ctx context.Context, room *domain.Room) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, active_stream_session_id, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		room.RoomID,
		room.InviteTokenHash,
		room.Status,
		room.OwnerSessionID,
		room.ActiveStreamSessionID,
		room.CreatedAt.UTC().Format(time.RFC3339),
		room.ExpiresAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert room: %w", err)
	}
	return nil
}

func (r *RoomRepo) GetByID(ctx context.Context, roomID string) (*domain.Room, error) {
	return r.scanRoom(r.db.QueryRowContext(ctx,
		`SELECT room_id, invite_token_hash, status, owner_session_id, active_stream_session_id, created_at, expires_at
		 FROM rooms WHERE room_id = ?`, roomID))
}

// ClaimActiveStream atomically occupies the room's single stream slot. The
// conditional UPDATE guarantees at most one caller wins a concurrent race: a
// zero row count means the slot was already occupied and ErrStreamSlotOccupied
// is returned.
func (r *RoomRepo) ClaimActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET active_stream_session_id = ? WHERE room_id = ? AND active_stream_session_id IS NULL`,
		streamSessionID, roomID)
	if err != nil {
		return fmt.Errorf("claim active stream: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("claim active stream rows affected: %w", err)
	}
	if affected == 0 {
		return domain.ErrStreamSlotOccupied
	}
	return nil
}

// ClearActiveStream releases the room's stream slot only when it is still held
// by streamSessionID, so a newer stream that already claimed the slot is never
// clobbered by a stale cleanup.
func (r *RoomRepo) ClearActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET active_stream_session_id = NULL WHERE room_id = ? AND active_stream_session_id = ?`,
		roomID, streamSessionID)
	if err != nil {
		return fmt.Errorf("clear active stream: %w", err)
	}
	return nil
}

func (r *RoomRepo) SetStatus(ctx context.Context, roomID string, status string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET status = ? WHERE room_id = ?`,
		status, roomID)
	if err != nil {
		return fmt.Errorf("set room status: %w", err)
	}
	return nil
}

func (r *RoomRepo) CountActiveParticipants(ctx context.Context, roomID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM participant_sessions WHERE room_id = ? AND left_at IS NULL`,
		roomID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active participants: %w", err)
	}
	return count, nil
}

func (r *RoomRepo) DeleteExpired(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM rooms WHERE expires_at < ? AND status = 'open'`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("delete expired rooms: %w", err)
	}
	return res.RowsAffected()
}

// CountActive returns the number of rooms that are open and not yet expired.
// It is the inverse population of DeleteExpired: status = 'open' and
// expires_at in the future. Timestamps are RFC 3339 text, so lexicographic
// comparison equals chronological comparison.
func (r *RoomRepo) CountActive(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM rooms WHERE status = 'open' AND expires_at > ?`,
		time.Now().UTC().Format(time.RFC3339)).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active rooms: %w", err)
	}
	return count, nil
}

func (r *RoomRepo) scanRoom(row *sql.Row) (*domain.Room, error) {
	var room domain.Room
	var createdAt, expiresAt string
	var activeStream sql.NullString

	err := row.Scan(
		&room.RoomID,
		&room.InviteTokenHash,
		&room.Status,
		&room.OwnerSessionID,
		&activeStream,
		&createdAt,
		&expiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, domain.ErrRoomNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan room: %w", err)
	}

	room.CreatedAt, err = time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return nil, fmt.Errorf("parse created_at: %w", err)
	}
	room.ExpiresAt, err = time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return nil, fmt.Errorf("parse expires_at: %w", err)
	}
	if activeStream.Valid {
		room.ActiveStreamSessionID = &activeStream.String
	}

	return &room, nil
}
