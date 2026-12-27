package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type StreamRepo struct {
	db *sql.DB
}

func NewStreamRepo(db *sql.DB) *StreamRepo {
	return &StreamRepo{db: db}
}

func (r *StreamRepo) Create(ctx context.Context, s *domain.StreamSession) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO stream_sessions
		 (stream_session_id, room_id, participant_session_id,
		  state, ingress_id, ingress_participant_identity, started_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
 ON CONFLICT(stream_session_id) DO UPDATE SET
 state=excluded.state, ingress_id=excluded.ingress_id,
 ingress_participant_identity=excluded.ingress_participant_identity, started_at=excluded.started_at
 WHERE stream_sessions.state='provisioning' AND stream_sessions.room_id=excluded.room_id
 AND stream_sessions.participant_session_id=excluded.participant_session_id`,
		s.StreamSessionID,
		s.RoomID,
		s.ParticipantSessionID,
		s.State,
		s.IngressID,
		s.IngressParticipantIdentity,
		s.StartedAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert stream session: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("confirm stream: %w", err)
	} else if n != 1 {
		return domain.ErrStreamNotActive
	}
	return nil
}

func (r *StreamRepo) GetByID(ctx context.Context, id string) (*domain.StreamSession, error) {
	return r.scanStream(r.db.QueryRowContext(ctx,
		`SELECT stream_session_id, room_id, participant_session_id,
		        state, ingress_id, ingress_participant_identity, started_at, ended_at
		 FROM stream_sessions WHERE stream_session_id = ?`, id))
}

func (r *StreamRepo) GetByIngressID(ctx context.Context, ingressID string) (*domain.StreamSession, error) {
	return r.scanStream(r.db.QueryRowContext(ctx,
		`SELECT stream_session_id, room_id, participant_session_id,
		        state, ingress_id, ingress_participant_identity, started_at, ended_at
		 FROM stream_sessions WHERE ingress_id = ? AND ended_at IS NULL
		 ORDER BY started_at DESC LIMIT 1`, ingressID))
}

func (r *StreamRepo) GetActiveByRoom(ctx context.Context, roomID string) (*domain.StreamSession, error) {
	return r.scanStream(r.db.QueryRowContext(ctx,
		`SELECT stream_session_id, room_id, participant_session_id,
		        state, ingress_id, ingress_participant_identity, started_at, ended_at
		 FROM stream_sessions WHERE room_id = ? AND ended_at IS NULL
		 ORDER BY started_at DESC LIMIT 1`, roomID))
}

func (r *StreamRepo) SetState(ctx context.Context, id string, state string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE stream_sessions SET state = ? WHERE stream_session_id = ? AND ended_at IS NULL`,
		state, id)
	if err != nil {
		return fmt.Errorf("set stream state: %w", err)
	}
	return nil
}

func (r *StreamRepo) End(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE stream_sessions SET ended_at = ?, state = 'stopped' WHERE stream_session_id = ?`,
		time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return fmt.Errorf("end stream session: %w", err)
	}
	return nil
}

// CountActive returns the number of stream sessions that have not ended
// (ended_at IS NULL) — the same active-stream condition GetActiveByRoom and
// GetByIngressID use. Server-side stream states include "starting", "stopping" and
// "stopped", so ended_at is the single source of "active".
func (r *StreamRepo) CountActive(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM stream_sessions WHERE ended_at IS NULL`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active streams: %w", err)
	}
	return count, nil
}

func (r *StreamRepo) scanStream(row *sql.Row) (*domain.StreamSession, error) {
	var s domain.StreamSession
	var startedAt string
	var endedAt, ingressID, ingressIdentity sql.NullString

	err := row.Scan(
		&s.StreamSessionID,
		&s.RoomID,
		&s.ParticipantSessionID,
		&s.State,
		&ingressID,
		&ingressIdentity,
		&startedAt,
		&endedAt,
	)
	if err == sql.ErrNoRows {
		return nil, domain.ErrStreamNotActive
	}
	if err != nil {
		return nil, fmt.Errorf("scan stream: %w", err)
	}

	s.StartedAt, err = time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return nil, fmt.Errorf("parse started_at: %w", err)
	}
	if endedAt.Valid {
		t, err := time.Parse(time.RFC3339, endedAt.String)
		if err != nil {
			return nil, fmt.Errorf("parse ended_at: %w", err)
		}
		s.EndedAt = &t
	}
	if ingressID.Valid {
		s.IngressID = &ingressID.String
	}
	if ingressIdentity.Valid {
		s.IngressParticipantIdentity = &ingressIdentity.String
	}

	return &s, nil
}
