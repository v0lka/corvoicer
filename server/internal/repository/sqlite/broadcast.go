package sqlite

import (
	"context"
	"fmt"

	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

// Serialize role changes with membership updates and slot reservation. Do
// not hold the database lock across a LiveKit call.
func (r *RoomRepo) UpdateBroadcast(ctx context.Context, id string, update repository.BroadcastUpdate) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin broadcast change: %w", err)
	}
	defer tx.Rollback()
	room, err := r.scanRoom(tx.QueryRowContext(ctx, selectRoom, id))
	if err != nil {
		return err
	}
	people, err := activeRoster(ctx, tx, id)
	if err != nil {
		return err
	}
	version := room.BroadcastVersion
	if err = update(room, people); err != nil {
		return err
	}
	if version != room.BroadcastVersion {
		_, err = tx.ExecContext(ctx, `UPDATE rooms SET broadcast_state=?,delegate_session_id=?,broadcast_version=? WHERE room_id=?`,
			room.BroadcastState, room.DelegateSessionID, room.BroadcastVersion, id)
		if err != nil {
			return fmt.Errorf("write broadcast change: %w", err)
		}
	}
	return tx.Commit()
}

// A failed deletion must not reopen the slot. Include expired rooms until
// their keys are gone and retry any interrupted local slot release. A
// `recovering` row whose slot was already released is included as well: it
// still has `ended_at IS NULL`, and nothing else would ever end it.
func (r *StreamRepo) PendingStops(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT s.stream_session_id FROM stream_sessions s JOIN rooms r
 ON r.active_stream_session_id=s.stream_session_id AND r.room_id=s.room_id
 WHERE r.status='closed' OR r.broadcast_state='revoking' OR s.state IN ('stopping','stopped','recovering')
 OR r.expires_at<=strftime('%Y-%m-%dT%H:%M:%SZ','now')
UNION
 SELECT s.stream_session_id FROM stream_sessions s
 WHERE s.state='recovering' AND s.ended_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM rooms r WHERE r.active_stream_session_id=s.stream_session_id)`)
	if err != nil {
		return nil, fmt.Errorf("read pending stops: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RecoverClaims runs once before serving requests. Legacy interrupted starts
// have only the slot. Neither form can be released without checking Ingress.
func (r *StreamRepo) RecoverClaims(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin claim recovery: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO stream_sessions
 (stream_session_id,room_id,participant_session_id,state,started_at)
 SELECT active_stream_session_id,room_id,owner_session_id,'recovering',strftime('%Y-%m-%dT%H:%M:%SZ','now')
 FROM rooms r WHERE active_stream_session_id IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM stream_sessions s WHERE s.stream_session_id=r.active_stream_session_id)`)
	if err != nil {
		return fmt.Errorf("restore missing stream claims: %w", err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE stream_sessions SET state='recovering' WHERE state='provisioning'`)
	if err != nil {
		return fmt.Errorf("recover interrupted claims: %w", err)
	}
	return tx.Commit()
}
