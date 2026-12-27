package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

// cleanupTimeout bounds the detached compensation and persistence steps of the
// stream lifecycle, so a dead request context or a hung LiveKit call cannot
// leak the room's stream slot.
const cleanupTimeout = 5 * time.Second

// detachedCleanupContext returns a cleanup context detached from the caller's
// cancellation and deadline (context.WithoutCancel) while still bounding the
// work to cleanupTimeout.
func detachedCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

type StreamService struct {
	rooms        repository.RoomRepository
	participants repository.ParticipantRepository
	streams      repository.StreamRepository
	ingress      IngressManager
	whipBaseURL  string
}

// IngressManager abstracts the LiveKit ingress lifecycle used by StreamService.
type IngressManager interface {
	CreateWHIPIngress(ctx context.Context, roomID string) (*lk.IngressResult, error)
	DeleteIngress(ctx context.Context, ingressID string) error
	RetireRoomIngress(ctx context.Context, roomID string) error
}

func NewStreamService(
	rooms repository.RoomRepository,
	participants repository.ParticipantRepository,
	streams repository.StreamRepository,
	ingress IngressManager,
	whipBaseURL string,
) *StreamService {
	return &StreamService{rooms: rooms, participants: participants, streams: streams, ingress: ingress, whipBaseURL: whipBaseURL}
}

type StartStreamResult struct {
	StreamSessionID            string `json:"stream_session_id"`
	WhipURL                    string `json:"whip_url"`
	WhipBearerToken            string `json:"whip_bearer_token"`
	IngressID                  string `json:"ingress_id"`
	IngressParticipantIdentity string `json:"ingress_participant_identity"`
}

func (s *StreamService) StartStream(ctx context.Context, roomID, participantSessionID string) (*StartStreamResult, error) {
	return s.StartWithVersion(ctx, roomID, participantSessionID, nil)
}

func (s *StreamService) StartWithVersion(ctx context.Context, roomID, participantSessionID string, version *int64) (*StartStreamResult, error) {
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return nil, err
	}

	if !controlsOBS(room, participantSessionID) {
		return nil, domain.ErrNotOwner
	}
	if (room.BroadcastState == "accepted" && version == nil) || (version != nil && *version != room.BroadcastVersion) {
		return nil, domain.ErrBroadcastVersion
	}
	if room.Status != "open" {
		return nil, domain.ErrRoomClosed
	}

	// An expired-but-open room (the cleanup reap has not caught up yet, or
	// DeleteExpired failed) accepts no new streams: join and rejoin already
	// answer ErrRoomExpired, so a fresh WHIP ingress must not start either.
	if time.Now().UTC().After(room.ExpiresAt) {
		return nil, domain.ErrRoomExpired
	}

	// Fast pre-check: reject an obviously occupied slot before any side effect.
	if room.ActiveStreamSessionID != nil {
		return nil, domain.ErrStreamSlotOccupied
	}

	streamID := uuid.New().String()

	// Atomically claim the slot. The conditional UPDATE guarantees a single
	// winner when two starts race for the same room.
	if err := s.rooms.ClaimActiveStream(ctx, roomID, streamID, participantSessionID, room.BroadcastVersion); err != nil {
		return nil, err
	}

	ingressResult, err := s.ingress.CreateWHIPIngress(ctx, roomID)
	if err != nil {
		// The request context may be dead precisely because the ingress call
		// failed (client gone); release the claim on a detached context so the
		// slot cannot leak permanently.
		cleanupCtx, cancel := detachedCleanupContext(ctx)
		defer cancel()
		// A lost response can leave a created endpoint with no recorded ID.
		if retireErr := s.ingress.RetireRoomIngress(cleanupCtx, roomID); retireErr != nil {
			markCtx, done := detachedCleanupContext(ctx)
			defer done()
			if markErr := s.streams.SetState(markCtx, streamID, "recovering"); markErr != nil {
				slog.Error("failed to queue interrupted preparation")
			}
			return nil, fmt.Errorf("create ingress: %w", err)
		}
		if clearErr := s.releasePreparation(cleanupCtx, roomID, streamID); clearErr != nil {
			slog.Error("failed to release stream slot after ingress creation failure",
				"room_id", roomID, "stream_id", streamID, "error", clearErr)
		}
		return nil, fmt.Errorf("create ingress: %w", err)
	}

	stream := &domain.StreamSession{
		StreamSessionID:            streamID,
		RoomID:                     roomID,
		ParticipantSessionID:       participantSessionID,
		State:                      "starting",
		IngressID:                  &ingressResult.IngressID,
		IngressParticipantIdentity: &ingressResult.ParticipantIdentity,
		StartedAt:                  time.Now().UTC(),
	}

	if err := s.streams.Create(ctx, stream); err != nil {
		// Both compensations are best-effort cleanup that must survive a dead
		// request context: run them on a detached, bounded context.
		cleanupCtx, cancel := detachedCleanupContext(ctx)
		defer cancel()
		if delErr := s.ingress.DeleteIngress(cleanupCtx, ingressResult.IngressID); delErr != nil {
			// Preserve the claim until the retirement worker confirms deletion.
			stream.State = "stopping"
			persistCtx, done := detachedCleanupContext(ctx)
			defer done()
			if s.streams.Create(persistCtx, stream) != nil {
				slog.Error("failed to record pending ingress retirement", "stream_id", streamID)
			}
			return nil, fmt.Errorf("create stream session: %w", err)
		}
		if clearErr := s.releasePreparation(cleanupCtx, roomID, streamID); clearErr != nil {
			slog.Error("failed to release stream slot after stream session create failure",
				"room_id", roomID, "stream_id", streamID, "error", clearErr)
		}
		return nil, fmt.Errorf("create stream session: %w", err)
	}

	// A revoke can commit after the claim but before provisioning completes.
	// Never return the WHIP key on a missing or inconclusive recheck.
	recheckCtx, cancel := detachedCleanupContext(ctx)
	defer cancel()
	current, roomErr := s.rooms.GetByID(recheckCtx, roomID)
	participant, memberErr := s.participants.GetByID(recheckCtx, participantSessionID)
	if roomErr != nil || memberErr != nil || participant.LeftAt != nil || participant.Kicked || participant.RoomID != roomID ||
		current.Status != "open" || !time.Now().Before(current.ExpiresAt) || current.BroadcastVersion != room.BroadcastVersion ||
		!controlsOBS(current, participantSessionID) || current.ActiveStreamSessionID == nil || *current.ActiveStreamSessionID != streamID {
		if s.EndActiveStream(ctx, stream) != nil {
			slog.Warn("aborted broadcast cleanup pending")
		}
		return nil, domain.ErrBroadcasterGone
	}

	// Use configured WHIP base URL if set, otherwise use the one from LiveKit
	whipURL := ingressResult.URL
	if s.whipBaseURL != "" {
		whipURL = s.whipBaseURL
	}

	return &StartStreamResult{
		StreamSessionID:            streamID,
		WhipURL:                    whipURL,
		WhipBearerToken:            ingressResult.StreamKey,
		IngressID:                  ingressResult.IngressID,
		IngressParticipantIdentity: ingressResult.ParticipantIdentity,
	}, nil
}

func (s *StreamService) StopStream(ctx context.Context, roomID, participantSessionID, streamSessionID string) error {
	stream, err := s.streams.GetByID(ctx, streamSessionID)
	if err != nil {
		return err
	}

	if stream.ParticipantSessionID != participantSessionID {
		return domain.ErrNotBroadcaster
	}

	// A stream session belongs to exactly one room; a mismatched room must not
	// end (or release the slot of) the session.
	if stream.RoomID != roomID {
		return domain.ErrStreamNotActive
	}

	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return err
	}
	if room.Status != "open" || !time.Now().Before(room.ExpiresAt) || !controlsOBS(room, participantSessionID) {
		return domain.ErrNotBroadcaster
	}
	p, err := s.participants.GetByID(ctx, participantSessionID)
	if err != nil || p.RoomID != roomID || p.LeftAt != nil || p.Kicked {
		return domain.ErrNotBroadcaster
	}
	if stream.State == "provisioning" || stream.State == "recovering" {
		return errors.New("preparation not yet reconciled")
	}
	if stream.EndedAt != nil || room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != streamSessionID {
		return domain.ErrStreamNotActive
	}
	return s.EndActiveStream(ctx, stream)
}

// A WHIP endpoint can outlive a publication. Even an ingress_ended
// notification must retire its key before the slot can be reused.
func (s *StreamService) EndActiveStreamByIngress(ctx context.Context, ingressID string) error {
	stream, err := s.streams.GetByIngressID(ctx, ingressID)
	if err != nil {
		return err
	}
	return s.EndActiveStream(ctx, stream)
}

func (s *StreamService) EndActiveStream(ctx context.Context, stream *domain.StreamSession) error {
	if stream == nil || stream.State == "provisioning" || stream.State == "recovering" {
		return nil
	}
	if stream.EndedAt == nil && stream.IngressID != nil {
		remote, cancel := context.WithTimeout(context.WithoutCancel(ctx), lk.DefaultCallTimeout)
		defer cancel()
		if err := s.ingress.DeleteIngress(remote, *stream.IngressID); err != nil {
			cleanup, done := detachedCleanupContext(ctx)
			defer done()
			markErr := s.streams.SetState(cleanup, stream.StreamSessionID, "stopping")
			return errors.Join(errors.New("ingress retirement pending"), markErr)
		}
	}
	dbCtx, cancel := detachedCleanupContext(ctx)
	defer cancel()

	var errs []error
	if err := s.streams.End(dbCtx, stream.StreamSessionID); err != nil {
		errs = append(errs, fmt.Errorf("end stream: %w", err))
	}
	// Always attempt the slot release: a failed End must not leave the room
	// stuck at 409 STREAM_SLOT_OCCUPIED.
	if err := s.rooms.ClearActiveStream(dbCtx, stream.RoomID, stream.StreamSessionID); err != nil {
		errs = append(errs, fmt.Errorf("clear active stream: %w", err))
	}

	return errors.Join(errs...)
}

func (s *StreamService) releasePreparation(ctx context.Context, room, id string) error {
	if err := s.streams.End(ctx, id); err != nil {
		return fmt.Errorf("end preparation: %w", err)
	}
	return s.rooms.ClearActiveStream(ctx, room, id)
}
