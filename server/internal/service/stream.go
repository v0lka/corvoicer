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
	// winner when two starts race for the same room. A lost claim is
	// classified so a stale version, a closed or expired room or a departed
	// broadcaster surfaces the error the client can act on instead of a
	// misleading "slot occupied".
	if err := s.rooms.ClaimActiveStream(ctx, roomID, streamID, participantSessionID, room.BroadcastVersion); err != nil {
		if errors.Is(err, domain.ErrStreamSlotOccupied) {
			return nil, s.classifyClaimFailure(ctx, roomID, participantSessionID, room.BroadcastVersion)
		}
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
			// The retirement is unconfirmed, so the slot stays claimed until
			// the worker retries it.
			slog.Error("failed to retire room ingress after ingress creation failure",
				"room_id", roomID, "stream_id", streamID, "error", retireErr)
			s.queueRecovery(ctx, roomID, streamID, participantSessionID, retireErr)
			return nil, fmt.Errorf("create ingress: %w", err)
		}
		if clearErr := s.releasePreparation(cleanupCtx, roomID, streamID); clearErr != nil {
			slog.Error("failed to release stream slot after ingress creation failure",
				"room_id", roomID, "stream_id", streamID, "error", clearErr)
			s.queueRecovery(ctx, roomID, streamID, participantSessionID, clearErr)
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
			if createErr := s.streams.Create(persistCtx, stream); createErr != nil {
				slog.Error("failed to record pending ingress retirement",
					"room_id", roomID, "stream_id", streamID, "error", createErr, "delete_error", delErr)
				// Nothing local records the pending retirement: hand the
				// interrupted preparation to the worker instead.
				s.queueRecovery(ctx, roomID, streamID, participantSessionID, createErr)
			} else {
				slog.Warn("pending ingress retirement recorded",
					"room_id", roomID, "stream_id", streamID, "delete_error", delErr)
			}
			return nil, fmt.Errorf("create stream session: %w", err)
		}
		if clearErr := s.releasePreparation(cleanupCtx, roomID, streamID); clearErr != nil {
			slog.Error("failed to release stream slot after stream session create failure",
				"room_id", roomID, "stream_id", streamID, "error", clearErr)
			s.queueRecovery(ctx, roomID, streamID, participantSessionID, clearErr)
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
		if endErr := s.EndActiveStream(ctx, stream); endErr != nil {
			slog.Warn("aborted broadcast cleanup pending",
				"room_id", roomID, "stream_id", streamID, "error", endErr)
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
	var errs []error
	if err := s.streams.End(ctx, id); err != nil {
		errs = append(errs, fmt.Errorf("end preparation: %w", err))
	}
	// Always attempt the slot release: a failed End must not leave the room
	// stuck at 409 STREAM_SLOT_OCCUPIED.
	if err := s.rooms.ClearActiveStream(ctx, room, id); err != nil {
		errs = append(errs, fmt.Errorf("clear active stream: %w", err))
	}
	return errors.Join(errs...)
}

// classifyClaimFailure re-reads the room and participant after a lost claim
// and maps the actual reason to the matching domain error. The claim's
// conditional UPDATE fails for any of its conditions; returning
// ErrStreamSlotOccupied for all of them would tell a client with stale rights
// or a departed broadcaster to wait for an occupied slot instead of
// refreshing rights or stopping.
//
// Room state and membership are checked before the broadcast version because
// the broadcast_close and broadcast_exit triggers bump broadcast_version in
// the same commit as a room close, an owner/delegate leave and a kick: a
// version check first would mask every one of those races as a stale version
// and make the closed, expired and departed outcomes unreachable.
func (s *StreamService) classifyClaimFailure(ctx context.Context, roomID, participantSessionID string, version int64) error {
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return domain.ErrStreamSlotOccupied
	}
	if room.Status != "open" {
		return domain.ErrRoomClosed
	}
	if time.Now().UTC().After(room.ExpiresAt) {
		return domain.ErrRoomExpired
	}
	participant, err := s.participants.GetByID(ctx, participantSessionID)
	if err != nil || participant.RoomID != roomID || participant.LeftAt != nil || participant.Kicked {
		return domain.ErrNotOwner
	}
	if room.BroadcastVersion != version || !controlsOBS(room, participantSessionID) {
		return domain.ErrBroadcastVersion
	}
	return domain.ErrStreamSlotOccupied
}

// queueRecovery makes an interrupted preparation visible to the retirement
// worker. ClaimActiveStream commits the conditional slot claim and the
// `provisioning` row in one transaction, so a claimed stream already has a
// row and recovery only moves it to `recovering`. Creating the row is a
// defensive fallback for a claim whose row is absent (a legacy claim recorded
// before the slot and row were written together, or a row removed outside the
// service), so the worker can still see the claim without a restart. A row
// whose preparation already ended keeps its terminal state: PendingStops
// selects it through the room's slot anyway, and resurrecting a finished
// stream as `recovering` would misreport it.
func (s *StreamService) queueRecovery(ctx context.Context, roomID, streamID, participantSessionID string, cause error) {
	markCtx, done := detachedCleanupContext(ctx)
	defer done()
	row, rowErr := s.streams.GetByID(markCtx, streamID)
	if rowErr == nil && row.EndedAt != nil {
		slog.Warn("interrupted preparation already ended; left to the retirement worker",
			"room_id", roomID, "stream_id", streamID, "cause", cause, "row", "ended")
		return
	}
	if rowErr != nil && errors.Is(rowErr, domain.ErrStreamNotActive) {
		createErr := s.streams.Create(markCtx, &domain.StreamSession{
			StreamSessionID:      streamID,
			RoomID:               roomID,
			ParticipantSessionID: participantSessionID,
			State:                "recovering",
			StartedAt:            time.Now().UTC(),
		})
		if createErr != nil {
			slog.Error("failed to queue interrupted preparation for recovery",
				"room_id", roomID, "stream_id", streamID, "error", createErr, "cause", cause)
			return
		}
		slog.Warn("interrupted preparation queued for recovery",
			"room_id", roomID, "stream_id", streamID, "cause", cause, "row", "created")
		return
	}
	if rowErr != nil {
		// Unknown read result: marking is the only attempt left, and SetState
		// is a no-op when the row is in fact absent.
		slog.Warn("interrupted preparation row unreadable; marking it anyway",
			"room_id", roomID, "stream_id", streamID, "error", rowErr, "cause", cause)
	}
	if markErr := s.streams.SetState(markCtx, streamID, "recovering"); markErr != nil {
		slog.Error("failed to queue interrupted preparation for recovery",
			"room_id", roomID, "stream_id", streamID, "error", markErr, "cause", cause)
		return
	}
	slog.Warn("interrupted preparation queued for recovery",
		"room_id", roomID, "stream_id", streamID, "cause", cause, "row", "marked")
}
