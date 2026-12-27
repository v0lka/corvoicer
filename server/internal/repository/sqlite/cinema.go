package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

// BEGIN IMMEDIATE serializes commands with room close, join, kick and leave.
// Pure reads do not rewrite the document.
func (r *RoomRepo) UpdateCinema(ctx context.Context, roomID string, update repository.CinemaUpdate) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cinema: %w", err)
	}
	defer tx.Rollback()
	room, err := r.scanRoom(tx.QueryRowContext(ctx, selectRoom, roomID))
	if err != nil {
		return err
	}
	roster, err := activeRoster(ctx, tx, roomID)
	if err != nil {
		return err
	}
	var session domain.CinemaSession
	var data string
	var left bool
	err = tx.QueryRowContext(ctx, `SELECT snapshot, host_left FROM cinema_sessions WHERE room_id=?`, roomID).Scan(&data, &left)
	if err == nil {
		if err := json.Unmarshal([]byte(data), &session); err != nil {
			return fmt.Errorf("decode cinema: %w", err)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read cinema: %w", err)
	}
	version, phase := session.Version, session.Phase
	if err := update(*room, roster, &session, left); err != nil {
		return err
	}
	if phase != "ended" && session.Phase == "ended" && (room.ActiveStreamSessionID != nil || room.BroadcastState == "accepted" || room.BroadcastState == "pending") {
		_, err = tx.ExecContext(ctx, `UPDATE rooms SET delegate_session_id='',broadcast_version=broadcast_version+1,
 broadcast_state=CASE WHEN active_stream_session_id IS NULL THEN 'owner' ELSE 'revoking' END WHERE room_id=?`, roomID)
		if err != nil {
			return fmt.Errorf("withdraw cinema assignment: %w", err)
		}
	}
	if session.Version != version || left {
		encoded, err := json.Marshal(session)
		if err != nil {
			return fmt.Errorf("encode cinema: %w", err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO cinema_sessions(room_id,snapshot) VALUES (?,?)
 ON CONFLICT(room_id) DO UPDATE SET snapshot=excluded.snapshot,host_left=0`, roomID, string(encoded))
		if err != nil {
			return fmt.Errorf("save cinema: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cinema: %w", err)
	}
	return nil
}

func activeRoster(ctx context.Context, tx *sql.Tx, roomID string) ([]domain.ParticipantSession, error) {
	rows, err := tx.QueryContext(ctx, `SELECT participant_session_id,display_name,role,public_id FROM participant_sessions
 WHERE room_id=? AND left_at IS NULL AND kicked=0 ORDER BY public_id`, roomID)
	if err != nil {
		return nil, fmt.Errorf("read room roster: %w", err)
	}
	defer rows.Close()
	var people []domain.ParticipantSession
	for rows.Next() {
		var p domain.ParticipantSession
		if err := rows.Scan(&p.ParticipantSessionID, &p.DisplayName, &p.Role, &p.PublicID); err != nil {
			return nil, fmt.Errorf("read room member: %w", err)
		}
		people = append(people, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate room roster: %w", err)
	}
	return people, nil
}
