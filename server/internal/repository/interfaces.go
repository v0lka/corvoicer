package repository

import (
	"context"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type BroadcastUpdate func(room *domain.Room, people []domain.ParticipantSession) error

type RoomRepository interface {
	UpdateBroadcast(ctx context.Context, roomID string, update BroadcastUpdate) error
	Create(ctx context.Context, room *domain.Room) error
	GetByID(ctx context.Context, roomID string) (*domain.Room, error)
	ClaimActiveStream(ctx context.Context, roomID, streamSessionID, actor string, version int64) error
	ClearActiveStream(ctx context.Context, roomID, streamSessionID string) error
	SetStatus(ctx context.Context, roomID string, status string) error
	CountActiveParticipants(ctx context.Context, roomID string) (int, error)
	DeleteExpired(ctx context.Context) (int64, error)
	// ListClosedNotExpired returns the ids of rooms with status = 'closed'
	// that are not yet expired: rooms still known to the database whose close
	// effects (LiveKit disconnects, left_at writes) may need a
	// reconciliation re-run.
	ListClosedNotExpired(ctx context.Context) ([]string, error)
	// CountActive returns the number of rooms that are open and not yet
	// expired (status = 'open' AND expires_at > now) — the active-rooms
	// gauge source.
	CountActive(ctx context.Context) (int, error)
}

type ParticipantRepository interface {
	GetByPublicID(ctx context.Context, id string) (*domain.ParticipantSession, error)
	Create(ctx context.Context, p *domain.ParticipantSession) error
	// CreateIfCapacity atomically inserts p only when the room has fewer than
	// maxActive active participants (left_at IS NULL); otherwise it returns
	// domain.ErrRoomFull without inserting.
	CreateIfCapacity(ctx context.Context, p *domain.ParticipantSession, maxActive int) error
	GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error)
	SetLeftAt(ctx context.Context, id string) error
	// Kick marks a participant as kicked and sets left_at in one statement,
	// removing the session from the active set and barring future rejoin.
	Kick(ctx context.Context, id string) error
	// ClearLeftAtIfCapacity atomically reactivates a left participant
	// (clears left_at) only when the room has fewer than maxActive active
	// participants; an already-active participant is an idempotent success.
	// A kicked participant (kicked = 1) is never reactivated and returns
	// domain.ErrParticipantKicked. Otherwise it returns domain.ErrRoomFull
	// without reactivating.
	ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error
	SetMutedByOwner(ctx context.Context, participantSessionID string, muted bool) error
	ListActiveByRoom(ctx context.Context, roomID string) ([]domain.ParticipantSession, error)
	// CountActive returns the number of participant sessions that have not
	// left (left_at IS NULL) across all rooms — the active-participants
	// gauge source.
	CountActive(ctx context.Context) (int, error)
}

type StreamRepository interface {
	Create(ctx context.Context, s *domain.StreamSession) error
	GetByID(ctx context.Context, id string) (*domain.StreamSession, error)
	GetByIngressID(ctx context.Context, ingressID string) (*domain.StreamSession, error)
	GetActiveByRoom(ctx context.Context, roomID string) (*domain.StreamSession, error)
	SetState(ctx context.Context, id string, state string) error
	End(ctx context.Context, id string) error
	// CountActive returns the number of stream sessions that have not ended
	// (ended_at IS NULL) — the same active-stream condition as
	// GetActiveByRoom/GetByIngressID, and the active-streams gauge source.
	CountActive(ctx context.Context) (int, error)
}

type MessageRepository interface {
	Chat(ctx context.Context, roomID string, cmd domain.ChatCommand) (domain.ChatPage, error)
	// MatchRetry returns the original receipt only for the exact same submission.
	MatchRetry(ctx context.Context, m *domain.ChatMessage) (string, time.Time, error)
	Create(ctx context.Context, m *domain.ChatMessage) error
	CountByRoom(ctx context.Context, roomID string) (int, error)
	DeleteOlderThan(ctx context.Context, roomID string, maxCount int) (int64, error)
	DeleteExpired(ctx context.Context, retentionDays int) (int64, error)
}

// CinemaUpdate runs inside one transaction with the room and active roster.
// Returning an error rolls back the entire update.
type CinemaUpdate func(room domain.Room, roster []domain.ParticipantSession, session *domain.CinemaSession, hostLeft bool) error

type CinemaRepository interface {
	UpdateCinema(ctx context.Context, roomID string, update CinemaUpdate) error
}
