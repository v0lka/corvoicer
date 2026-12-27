package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type MessageRepo struct {
	db *sql.DB
}

func NewMessageRepo(db *sql.DB) *MessageRepo {
	return &MessageRepo{db: db}
}

func (r *MessageRepo) Create(ctx context.Context, m *domain.ChatMessage) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO chat_messages (message_id, room_id, participant_session_id, client_message_id, text, created_at, reply_to, mention_id)
 SELECT ?, ?, ?, ?, ?, ?, ?, ?
 FROM rooms r JOIN participant_sessions p ON p.room_id=r.room_id
 WHERE r.room_id=? AND p.participant_session_id=? AND p.left_at IS NULL AND p.kicked=0
 AND r.status='open' AND r.expires_at>strftime('%Y-%m-%dT%H:%M:%SZ','now')
 AND (?='' OR EXISTS(SELECT 1 FROM chat_messages WHERE room_id=r.room_id AND message_id=?))
 AND (?='' OR EXISTS(SELECT 1 FROM participant_sessions WHERE room_id=r.room_id AND public_id=?))`,
		m.MessageID,
		m.RoomID,
		m.ParticipantSessionID,
		m.ClientMessageID,
		m.Text,
		m.CreatedAt.UTC().Format(time.RFC3339),
		m.ReplyTo, m.Mention,
		m.RoomID, m.ParticipantSessionID,
		m.ReplyTo, m.ReplyTo,
		m.Mention, m.Mention,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.ErrMessageDuplicate
		}
		return fmt.Errorf("insert message: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return domain.ErrChatAccess
	}
	return nil
}

func (r *MessageRepo) MatchRetry(ctx context.Context, m *domain.ChatMessage) (string, time.Time, error) {
	var id, stored string
	err := r.db.QueryRowContext(ctx,
		`SELECT message_id, created_at FROM chat_messages
 WHERE room_id = ? AND client_message_id = ? AND participant_session_id = ? AND text = ? AND reply_to=? AND mention_id=? AND edited=0 AND deleted=0`,
		m.RoomID, m.ClientMessageID, m.ParticipantSessionID, m.Text, m.ReplyTo, m.Mention).Scan(&id, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, domain.ErrMessageDuplicate
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("match message retry: %w", err)
	}
	at, err := time.Parse(time.RFC3339, stored)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("parse message receipt: %w", err)
	}
	return id, at, nil
}

func (r *MessageRepo) CountByRoom(ctx context.Context, roomID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM chat_messages WHERE room_id = ?`, roomID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count messages: %w", err)
	}
	return count, nil
}

func (r *MessageRepo) DeleteOlderThan(ctx context.Context, roomID string, maxCount int) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM chat_messages WHERE room_id = ? AND message_id NOT IN (
			SELECT message_id FROM chat_messages WHERE room_id = ?
			ORDER BY sequence DESC LIMIT ?
		)`, roomID, roomID, maxCount)
	if err != nil {
		return 0, fmt.Errorf("delete excess messages: %w", err)
	}
	return res.RowsAffected()
}

func (r *MessageRepo) DeleteExpired(ctx context.Context, retentionDays int) (int64, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format(time.RFC3339)
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM chat_messages WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete expired messages: %w", err)
	}
	return res.RowsAffected()
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	// The modernc.org/sqlite driver returns errors with an error code.
	// SQLITE_CONSTRAINT_UNIQUE = 2067 is the specific unique-violation code.
	// We deliberately do NOT match the umbrella SQLITE_CONSTRAINT (19) here,
	// since it also covers NOT NULL, CHECK and FOREIGN KEY violations that
	// should not be reported as a duplicate.
	type sqliteErr interface {
		Code() int
	}
	var sqErr sqliteErr
	if errors.As(err, &sqErr) {
		return sqErr.Code() == 2067
	}
	// Fallback for drivers that don't expose structured error codes
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return true
	}
	return false
}
