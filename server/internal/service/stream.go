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
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return nil, err
	}

	// Only the room owner can start a stream
	if room.OwnerSessionID != participantSessionID {
		return nil, domain.ErrNotOwner
	}

	// Room-status and expiry gates, aligned with Join/Rejoin: only an open,
	// unexpired room accepts new streams. Together with the post-commit
	// stream re-check in CloseRoom this narrows the start-vs-close race
	// window but does not close it: ClaimActiveStream carries no room-status
	// condition, so a start that slips between CloseRoom's commit and its
	// repository re-read — or between this gate and the slot claim — can
	// still leave a live ingress pushing into a closed room. That residual is
	// bounded by the close-reconciliation pass: every tick ends any active
	// stream still attached to a closed room (delete ingress -> end session
	// -> release slot), retrying on each pass while the room is closed and
	// unexpired.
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
	if err := s.rooms.ClaimActiveStream(ctx, roomID, streamID); err != nil {
		return nil, err
	}

	ingressResult, err := s.ingress.CreateWHIPIngress(ctx, roomID)
	if err != nil {
		// The request context may be dead precisely because the ingress call
		// failed (client gone); release the claim on a detached context so the
		// slot cannot leak permanently.
		cleanupCtx, cancel := detachedCleanupContext(ctx)
		defer cancel()
		if clearErr := s.rooms.ClearActiveStream(cleanupCtx, roomID, streamID); clearErr != nil {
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
			slog.Error("failed to delete ingress after stream session create failure",
				"ingress_id", ingressResult.IngressID, "error", delErr)
		}
		if clearErr := s.rooms.ClearActiveStream(cleanupCtx, roomID, streamID); clearErr != nil {
			slog.Error("failed to release stream slot after stream session create failure",
				"room_id", roomID, "stream_id", streamID, "error", clearErr)
		}
		return nil, fmt.Errorf("create stream session: %w", err)
	}

	// The broadcaster may have left the room while the ingress was being
	// created: LeaveRoom resolves the stream from the room's slot and cannot
	// see a claimed-but-not-yet-inserted row, so it cannot end this stream
	// (its ErrStreamNotActive is swallowed on purpose). Re-check the
	// broadcaster's session after the insert — a session that has left (or is
	// gone entirely) triggers the full termination sequence here, so the
	// common leave-during-start case does not leak the slot or the ingress.
	// The lookup runs on a detached bounded context so a dead request context
	// cannot disable the re-check. On a transient lookup failure the stream
	// keeps running — LeaveRoom still covers a leave that lands after this
	// re-check, and a stream left attached to the room is ended by the close
	// path's post-commit re-read and the close-reconciliation pass once the
	// room closes.
	recheckCtx, recheckCancel := detachedCleanupContext(ctx)
	defer recheckCancel()
	participant, err := s.participants.GetByID(recheckCtx, participantSessionID)
	switch {
	case err != nil && !errors.Is(err, domain.ErrParticipantNotFound):
		// Transient lookup failure: keep the stream running; LeaveRoom still
		// covers a leave that lands after this re-check.
		slog.Error("failed to re-check the broadcaster after stream start",
			"room_id", roomID, "stream_id", streamID, "error", err)
	case err != nil || participant.LeftAt != nil:
		cleanupCtx, cancel := detachedCleanupContext(ctx)
		defer cancel()
		if endErr := s.EndActiveStream(cleanupCtx, stream); endErr != nil {
			slog.Error("failed to end stream after the broadcaster left during start",
				"room_id", roomID, "stream_id", streamID, "error", endErr)
		}
		return nil, fmt.Errorf("broadcaster left during stream start: %w", domain.ErrBroadcasterGone)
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

	return s.EndActiveStream(ctx, stream)
}

// EndActiveStream terminates an active stream session. It is the single
// termination sequence of the stream lifecycle: tear down the LiveKit ingress
// (logged and continued on failure), end the stream session, then release the
// room's active-stream slot if it is still held by this stream. StopStream and
// RoomService.LeaveRoom call it.
func (s *StreamService) EndActiveStream(ctx context.Context, stream *domain.StreamSession) error {
	return s.endStream(ctx, stream, true)
}

// EndActiveStreamByIngress resolves the active stream session for a LiveKit
// ingress id and terminates it. It is the webhook path: LiveKit sends
// ingress_ended only after the ingress is gone, so the outbound DeleteIngress
// is skipped and only the local persistence cleanup runs. A missing session
// returns domain.ErrStreamNotActive.
func (s *StreamService) EndActiveStreamByIngress(ctx context.Context, ingressID string) error {
	stream, err := s.streams.GetByIngressID(ctx, ingressID)
	if err != nil {
		return err
	}
	return s.endStream(ctx, stream, false)
}

// endStream is the shared termination sequence. deleteIngress controls whether
// the outbound LiveKit DeleteIngress call is issued (false on the webhook path,
// where the ingress has already ended). A failing DeleteIngress is logged and
// cleanup continues. The persistence steps (streams.End and
// rooms.ClearActiveStream) run on a detached, bounded context so a dead caller
// deadline or a slow LiveKit call cannot starve the DB cleanup; the slot is
// always released even when streams.End fails.
func (s *StreamService) endStream(ctx context.Context, stream *domain.StreamSession, deleteIngress bool) error {
	if stream == nil {
		return nil
	}

	if deleteIngress && stream.IngressID != nil {
		if err := s.ingress.DeleteIngress(ctx, *stream.IngressID); err != nil {
			slog.Error("failed to delete ingress during stream end", "ingress_id", *stream.IngressID, "error", err)
			// continue with cleanup to avoid blocking the caller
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
