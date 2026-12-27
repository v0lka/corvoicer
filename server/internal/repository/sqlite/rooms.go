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
	mode := room.Mode
	if mode == "" {
		mode = domain.ModeStream
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO rooms (room_id, invite_token_hash, status, owner_session_id, active_stream_session_id, created_at, expires_at, name, mode)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		room.RoomID,
		room.InviteTokenHash,
		room.Status,
		room.OwnerSessionID,
		room.ActiveStreamSessionID,
		room.CreatedAt.UTC().Format(time.RFC3339),
		room.ExpiresAt.UTC().Format(time.RFC3339), room.Name, mode,
	)
	if err != nil {
		return fmt.Errorf("insert room: %w", err)
	}
	return nil
}

const selectRoom = `SELECT room_id, invite_token_hash, status, owner_session_id, active_stream_session_id, created_at, expires_at, name, mode, broadcast_state, delegate_session_id, broadcast_version FROM rooms WHERE room_id=?`

func (r *RoomRepo) GetByID(ctx context.Context, roomID string) (*domain.Room, error) {
	return r.scanRoom(r.db.QueryRowContext(ctx, selectRoom, roomID))
}

// Authorization and reservation have the same serialization point as an
// offer, revoke, exit or close. A stale preflight is never sufficient.
func (r *RoomRepo) ClaimActiveStream(ctx context.Context, roomID, streamSessionID, actor string, version int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin stream claim: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE rooms SET active_stream_session_id=?
 WHERE room_id=? AND active_stream_session_id IS NULL AND broadcast_version=?
 AND status='open' AND expires_at>strftime('%Y-%m-%dT%H:%M:%SZ','now')
 AND ((broadcast_state='owner' AND owner_session_id=?) OR (broadcast_state='accepted' AND delegate_session_id=?))
 AND EXISTS (SELECT 1 FROM participant_sessions p WHERE p.room_id=rooms.room_id AND p.participant_session_id=? AND p.left_at IS NULL AND p.kicked=0)`,
		streamSessionID, roomID, version, actor, actor, actor)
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
	if _, err = tx.ExecContext(ctx, `INSERT INTO stream_sessions
 (stream_session_id,room_id,participant_session_id,state,started_at)
 VALUES(?,?,?,'provisioning',strftime('%Y-%m-%dT%H:%M:%SZ','now'))`, streamSessionID, roomID, actor); err != nil {
		return fmt.Errorf("record stream claim: %w", err)
	}
	return tx.Commit()
}

// ClearActiveStream releases the room's stream slot only when it is still held
// by streamSessionID, so a newer stream that already claimed the slot is never
// clobbered by a stale cleanup.
func (r *RoomRepo) ClearActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET active_stream_session_id = NULL,
 broadcast_version=broadcast_version+(broadcast_state='revoking'),
 broadcast_state=CASE WHEN broadcast_state='revoking' THEN 'owner' ELSE broadcast_state END WHERE room_id = ? AND active_stream_session_id = ?`,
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

// DeleteExpired keeps expired slots until ingress cleanup, regardless of status: an
// expired open room and an expired closed room are both garbage. Deletion
// cascades to the room's participant sessions and stream sessions
// (ON DELETE CASCADE, see migrations). The status filter was dropped when
// room closing landed: a closed room that is never otherwise referenced must
// still be reaped once expired, or it would linger forever.
func (r *RoomRepo) DeleteExpired(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM rooms WHERE expires_at < ? AND active_stream_session_id IS NULL`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("delete expired rooms: %w", err)
	}
	return res.RowsAffected()
}

// ListClosedNotExpired returns the ids of rooms with status = 'closed' that
// are not yet expired. These rooms are still known to the database (their
// sessions have not been reaped by DeleteExpired) and can still carry
// participants a failed close could not disconnect — the reconciliation
// source for RoomService.ReconcileClosedRooms.
func (r *RoomRepo) ListClosedNotExpired(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT room_id FROM rooms WHERE status = 'closed' AND expires_at > ?`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("list closed rooms: %w", err)
	}
	defer rows.Close()

	var result []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan closed room id: %w", err)
		}
		result = append(result, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate closed rooms: %w", err)
	}
	return result, nil
}

// CountActive returns the number of rooms that are open and not yet expired.
// It is the active-rooms gauge source: status = 'open' and expires_at in the
// future. (DeleteExpired is no longer the exact inverse: since room closing,
// it also reaps expired closed rooms, which CountActive never counts.)
// Timestamps are RFC 3339 text, so lexicographic comparison equals
// chronological comparison.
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
		&expiresAt, &room.Name, &room.Mode, &room.BroadcastState, &room.DelegateSessionID, &room.BroadcastVersion,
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
