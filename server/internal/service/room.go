package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

type RoomService struct {
	rooms           repository.RoomRepository
	participants    repository.ParticipantRepository
	streams         repository.StreamRepository
	invites         *InviteService
	lkRoomService   LiveKitRoomService
	streamEnder     StreamEnder
	defaultTTL      time.Duration
	maxParticipants int
}

type LiveKitRoomService interface {
	MuteParticipantTrack(ctx context.Context, roomName, identity string, muted bool) error
	UpdateParticipantMetadata(ctx context.Context, roomName, identity string, metadata string) error
	RemoveParticipant(ctx context.Context, roomName, identity string) error
}

// StreamEnder terminates an active stream session on behalf of the room layer.
// It is satisfied by *StreamService, which owns the single termination
// sequence (delete ingress -> end session -> clear active-stream slot).
type StreamEnder interface {
	EndActiveStream(ctx context.Context, stream *domain.StreamSession) error
}

func NewRoomService(
	rooms repository.RoomRepository,
	participants repository.ParticipantRepository,
	streams repository.StreamRepository,
	invites *InviteService,
	lkRoomService LiveKitRoomService,
	streamEnder StreamEnder,
	defaultTTL time.Duration,
	maxParticipants int,
) *RoomService {
	return &RoomService{
		rooms:           rooms,
		participants:    participants,
		streams:         streams,
		invites:         invites,
		lkRoomService:   lkRoomService,
		streamEnder:     streamEnder,
		defaultTTL:      defaultTTL,
		maxParticipants: maxParticipants,
	}
}

type RoomDetails struct {
	Name      string
	Mode      string
	ExpiresAt time.Time
}

func details(room *domain.Room) RoomDetails {
	return RoomDetails{Name: room.Name, Mode: room.Mode, ExpiresAt: room.ExpiresAt}
}

type CreateRoomResult struct {
	RoomDetails
	PublicID       string `json:"-"`
	RoomID         string `json:"room_id"`
	InviteToken    string `json:"invite_token"`
	InviteURL      string `json:"invite_url"`
	OwnerSessionID string `json:"owner_session_id"`
}

func (s *RoomService) CreateRoom(ctx context.Context, ownerDisplayName, name, mode string) (*CreateRoomResult, error) {
	roomID := uuid.New().String()
	ownerSessionID := uuid.New().String()
	now := time.Now().UTC()
	expiresAt := now.Add(s.defaultTTL)

	inviteToken := s.invites.GenerateToken(roomID, expiresAt)
	tokenHash := s.invites.HashToken(inviteToken)

	room := &domain.Room{
		Name:            name,
		Mode:            mode,
		RoomID:          roomID,
		InviteTokenHash: tokenHash,
		Status:          "open",
		OwnerSessionID:  ownerSessionID,
		CreatedAt:       now,
		ExpiresAt:       expiresAt,
	}

	if err := s.rooms.Create(ctx, room); err != nil {
		return nil, fmt.Errorf("create room: %w", err)
	}

	owner := &domain.ParticipantSession{
		PublicID:             "p_" + uuid.NewString(),
		ParticipantSessionID: ownerSessionID,
		RoomID:               roomID,
		DisplayName:          ownerDisplayName,
		Role:                 "owner",
		JoinedAt:             now,
	}

	if err := s.participants.Create(ctx, owner); err != nil {
		return nil, fmt.Errorf("create owner session: %w", err)
	}

	return &CreateRoomResult{
		PublicID:       owner.PublicID,
		RoomDetails:    details(room),
		RoomID:         roomID,
		InviteToken:    inviteToken,
		InviteURL:      "corvoicer://join?token=" + inviteToken,
		OwnerSessionID: ownerSessionID,
	}, nil
}

type JoinRoomResult struct {
	RoomDetails
	PublicID             string      `json:"-"`
	RoomID               string      `json:"room_id"`
	ParticipantSessionID string      `json:"participant_session_id"`
	Role                 string      `json:"role"`
	ActiveStream         *StreamInfo `json:"active_stream,omitempty"`
}

func (s *RoomService) invitedRoom(ctx context.Context, inviteToken string) (*domain.Room, error) {
	roomID, err := s.invites.ValidateToken(inviteToken)
	if err != nil {
		return nil, err
	}

	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return nil, err
	}

	if room.Status != "open" {
		return nil, domain.ErrRoomClosed
	}

	if !time.Now().UTC().Before(room.ExpiresAt) {
		return nil, domain.ErrRoomExpired
	}

	return room, nil
}

type RoomPreview struct {
	Name             string `json:"name"`
	Mode             string `json:"mode"`
	ParticipantCount int    `json:"participant_count"`
	Capacity         int    `json:"capacity"`
	ActiveStream     bool   `json:"active_stream"`
}

func (s *RoomService) PreviewRoom(ctx context.Context, inviteToken string) (*RoomPreview, error) {
	room, err := s.invitedRoom(ctx, inviteToken)
	if err != nil {
		return nil, err
	}
	count, err := s.rooms.CountActiveParticipants(ctx, room.RoomID)
	if err != nil {
		return nil, fmt.Errorf("count participants: %w", err)
	}
	return &RoomPreview{
		Name:             room.Name,
		Mode:             room.Mode,
		ParticipantCount: count,
		Capacity:         s.maxParticipants,
		ActiveStream:     room.ActiveStreamSessionID != nil,
	}, nil
}

func (s *RoomService) JoinRoom(ctx context.Context, inviteToken string, displayName string) (*JoinRoomResult, error) {
	room, err := s.invitedRoom(ctx, inviteToken)
	if err != nil {
		return nil, err
	}
	roomID := room.RoomID
	sessionID := uuid.New().String()
	participant := &domain.ParticipantSession{
		PublicID:             "p_" + uuid.NewString(),
		ParticipantSessionID: sessionID,
		RoomID:               roomID,
		DisplayName:          displayName,
		Role:                 "member",
		JoinedAt:             time.Now().UTC(),
	}

	// Capacity is checked and the session inserted atomically; the room state
	// and expiry checks above remain a non-atomic precondition.
	if err := s.participants.CreateIfCapacity(ctx, participant, s.maxParticipants); err != nil {
		if errors.Is(err, domain.ErrRoomFull) {
			return nil, domain.ErrRoomFull
		}
		return nil, fmt.Errorf("create participant: %w", err)
	}

	result := &JoinRoomResult{
		PublicID:             participant.PublicID,
		RoomDetails:          details(room),
		RoomID:               roomID,
		ParticipantSessionID: sessionID,
		Role:                 "member",
	}

	// Check if there's an active stream in the room
	if room.ActiveStreamSessionID != nil {
		stream, err := s.streams.GetByID(ctx, *room.ActiveStreamSessionID)
		if err == nil {
			result.ActiveStream = &StreamInfo{
				StreamSessionID: stream.StreamSessionID,
				State:           stream.State,
			}
		} else if !errors.Is(err, domain.ErrStreamNotActive) {
			slog.Error("unexpected error fetching active stream", "error", err)
		}
	}

	return result, nil
}

type RoomInfo struct {
	RoomID           string `json:"room_id"`
	Status           string `json:"status"`
	ActiveStream     bool   `json:"active_stream"`
	ParticipantCount int    `json:"participant_count"`
}

func (s *RoomService) GetRoomInfo(ctx context.Context, roomID string) (*RoomInfo, error) {
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return nil, err
	}

	count, err := s.rooms.CountActiveParticipants(ctx, roomID)
	if err != nil {
		return nil, fmt.Errorf("count participants: %w", err)
	}

	return &RoomInfo{
		RoomID:           room.RoomID,
		Status:           room.Status,
		ActiveStream:     room.ActiveStreamSessionID != nil,
		ParticipantCount: count,
	}, nil
}

func (s *RoomService) LeaveRoom(ctx context.Context, participantSessionID string) error {
	participant, err := s.participants.GetByID(ctx, participantSessionID)
	if err != nil {
		return err
	}

	if err := s.participants.SetLeftAt(ctx, participantSessionID); err != nil {
		return fmt.Errorf("set left_at: %w", err)
	}

	room, err := s.rooms.GetByID(ctx, participant.RoomID)
	if err != nil {
		return err
	}

	// If the leaving participant is the active broadcaster, end the stream.
	// An in-flight preparation retains its slot until StartWithVersion
	// rechecks membership and retires the newly created endpoint.
	if room.ActiveStreamSessionID != nil {
		stream, err := s.streams.GetByID(ctx, *room.ActiveStreamSessionID)
		if err == nil && (stream.ParticipantSessionID == participantSessionID || room.OwnerSessionID == participantSessionID) {
			if err := s.streamEnder.EndActiveStream(ctx, stream); err != nil {
				slog.Error("failed to end stream during leave", "stream_session_id", stream.StreamSessionID, "error", err)
			}
		} else if err != nil && !errors.Is(err, domain.ErrStreamNotActive) {
			slog.Error("unexpected error fetching stream on leave", "error", err)
		}
	}

	return nil
}

type RejoinRoomResult struct {
	RoomDetails
	PublicID             string      `json:"-"`
	RoomID               string      `json:"room_id"`
	ParticipantSessionID string      `json:"participant_session_id"`
	Role                 string      `json:"role"`
	DisplayName          string      `json:"display_name"`
	MutedByOwner         bool        `json:"muted_by_owner"`
	ActiveStream         *StreamInfo `json:"active_stream,omitempty"`
}

type CloseRoomResult struct {
	Closed bool `json:"closed"`
}

// CloseRoom shuts a room down on the owner's request. It is idempotent: an
// already-closed room answers success without repeating the close effects.
// The sequence is: owner check -> status = closed (the authoritative commit)
// -> resolve the active stream from the repository and end it via StreamEnder
// -> disconnect every active participant from LiveKit and mark them left.
// The stream is resolved after the status commit — not from the pre-close
// snapshot — so a start that claims the slot while the close is in flight is
// still terminated. After the status commit the downstream steps are
// best-effort: their failures are logged and the close still reports success,
// because the closed status already rejects every future join and rejoin. A
// participant whose LiveKit removal fails is deliberately NOT marked left:
// the session stays active, so ReconcileClosedRooms retries the disconnect +
// left_at pair until it succeeds (bounded by the room's expiry).
func (s *RoomService) CloseRoom(ctx context.Context, roomID, requesterSessionID string) (*CloseRoomResult, error) {
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return nil, err
	}

	if room.OwnerSessionID != requesterSessionID {
		return nil, domain.ErrNotOwner
	}

	// Idempotency: an already-closed room needs no further effects.
	if room.Status == "closed" {
		return &CloseRoomResult{Closed: true}, nil
	}

	if err := s.rooms.SetStatus(ctx, roomID, "closed"); err != nil {
		return nil, fmt.Errorf("set room status closed: %w", err)
	}

	// End the active stream through the single termination sequence. The
	// authoritative lookup is the repository, re-checked after the status
	// commit: the pre-close snapshot field can miss a start that claims the
	// slot in the window between GetByID and SetStatus.
	stream, err := s.streams.GetActiveByRoom(ctx, roomID)
	if err == nil {
		if err := s.streamEnder.EndActiveStream(ctx, stream); err != nil {
			slog.Error("failed to end stream during close", "stream_session_id", stream.StreamSessionID, "error", err)
		}
	} else if !errors.Is(err, domain.ErrStreamNotActive) {
		slog.Error("unexpected error fetching stream on close", "error", err)
	}

	// Disconnect every still-active participant (the owner included) from
	// LiveKit and mark the sessions left. Best-effort per the close
	// contract: the status commit already succeeded, so this failure is
	// logged and the close still reports success — the reconciliation pass
	// retries the disconnect + left_at pair for sessions still marked active.
	active, err := s.participants.ListActiveByRoom(ctx, roomID)
	if err != nil {
		slog.Error("failed to list active participants during close; reconciliation will retry", "room_id", roomID, "error", err)
		return &CloseRoomResult{Closed: true}, nil
	}
	for _, p := range active {
		if err := s.lkRoomService.RemoveParticipant(ctx, roomID, p.PublicID); err != nil {
			// Leave the session active (no left_at write): the reconciliation
			// pass re-attempts the disconnect + left_at pair for sessions
			// still marked active, so the orphan connection stays bounded
			// instead of being written away behind a failed removal.
			// participant_session_id is deliberately not logged: session ids
			// are bearer-equivalent credentials (see SECURITY.md).
			slog.Error("failed to remove participant during close; session left active for reconciliation", "room_id", roomID, "error", err)
			continue
		}
		if err := s.participants.SetLeftAt(ctx, p.ParticipantSessionID); err != nil {
			slog.Error("failed to set left_at during close", "room_id", roomID, "error", err)
		}
	}

	return &CloseRoomResult{Closed: true}, nil
}

// ReconcileClosedRooms re-runs the best-effort close effects for rooms that
// are closed but not yet expired. CloseRoom commits the closed status first
// and then disconnects participants and marks them left on a best-effort
// basis; when a LiveKit call or a left_at write fails, the affected
// participant stays connected to a room that already rejects every join and
// rejoin. The reconciliation pass — run on the cleanup schedule in
// cmd/server/main.go — finds such rooms by their sessions that are still
// marked active and re-attempts the disconnect and the left_at write until
// the room expires and is reaped. It also ends any active stream still
// attached to a closed room: such a stream is an orphan by definition,
// because CloseRoom's post-commit re-read ends the stream it can see and a
// start slipping past that re-read inserts its row afterwards. The pass is
// idempotent: a fully processed closed room has no active sessions and no
// active stream left.
func (s *RoomService) ReconcileClosedRooms(ctx context.Context) error {
	roomIDs, err := s.rooms.ListClosedNotExpired(ctx)
	if err != nil {
		return fmt.Errorf("list closed rooms: %w", err)
	}

	for _, roomID := range roomIDs {
		active, err := s.participants.ListActiveByRoom(ctx, roomID)
		if err != nil {
			slog.Error("failed to list active participants during close reconciliation", "room_id", roomID, "error", err)
			continue
		}
		for _, p := range active {
			if err := s.lkRoomService.RemoveParticipant(ctx, roomID, p.PublicID); err != nil {
				// Leave the session active (no left_at write): the next tick
				// retries the disconnect + left_at pair, so the orphan stays
				// bounded by the room's expiry instead of being written away
				// behind a failed removal.
				// participant_session_id is deliberately not logged: session
				// ids are bearer-equivalent credentials (see SECURITY.md).
				slog.Error("failed to remove participant during close reconciliation; session left active for the next tick", "room_id", roomID, "error", err)
				continue
			}
			if err := s.participants.SetLeftAt(ctx, p.ParticipantSessionID); err != nil {
				slog.Error("failed to set left_at during close reconciliation", "room_id", roomID, "error", err)
			}
		}

		// Stream backstop: a start slipping between CloseRoom's status commit
		// and its post-commit re-read — or after the re-read, while the
		// participant loop runs — can leave a live WHIP ingress and a
		// 409-locked slot in a closed room. Any active stream attached to a
		// closed room is an orphan by definition, so this pass runs the full
		// termination sequence on it (delete ingress -> end session -> release
		// slot), retrying on each tick while the room is closed and unexpired.
		stream, err := s.streams.GetActiveByRoom(ctx, roomID)
		if err == nil {
			if err := s.streamEnder.EndActiveStream(ctx, stream); err != nil {
				slog.Error("failed to end orphan stream during close reconciliation", "room_id", roomID, "stream_session_id", stream.StreamSessionID, "error", err)
			}
		} else if !errors.Is(err, domain.ErrStreamNotActive) {
			slog.Error("unexpected error fetching stream during close reconciliation", "room_id", roomID, "error", err)
		}
	}

	return nil
}

type StreamInfo struct {
	StreamSessionID string `json:"stream_session_id"`
	State           string `json:"state"`
}

func (s *RoomService) RejoinRoom(ctx context.Context, participantSessionID string) (*RejoinRoomResult, error) {
	participant, err := s.participants.GetByID(ctx, participantSessionID)
	if err != nil {
		return nil, err
	}

	// A kicked participant is permanently barred from rejoining this session:
	// re-entry requires a fresh join through the invite token, which creates a
	// new participant session.
	if participant.Kicked {
		return nil, domain.ErrParticipantKicked
	}

	room, err := s.rooms.GetByID(ctx, participant.RoomID)
	if err != nil {
		return nil, err
	}

	if room.Status != "open" {
		return nil, domain.ErrRoomClosed
	}

	if time.Now().UTC().After(room.ExpiresAt) {
		return nil, domain.ErrRoomExpired
	}

	// Reactivating the participant is capacity-checked atomically: a room at
	// the active-participant cap rejects the rejoin with ErrRoomFull.
	if err := s.participants.ClearLeftAtIfCapacity(ctx, participantSessionID, s.maxParticipants); err != nil {
		if errors.Is(err, domain.ErrRoomFull) {
			return nil, domain.ErrRoomFull
		}
		return nil, fmt.Errorf("clear left_at: %w", err)
	}

	result := &RejoinRoomResult{
		PublicID:             participant.PublicID,
		RoomDetails:          details(room),
		RoomID:               participant.RoomID,
		ParticipantSessionID: participant.ParticipantSessionID,
		Role:                 participant.Role,
		DisplayName:          participant.DisplayName,
		MutedByOwner:         participant.MutedByOwner,
	}

	// Check if there's an active stream and if this participant is the broadcaster
	if room.ActiveStreamSessionID != nil {
		stream, err := s.streams.GetByID(ctx, *room.ActiveStreamSessionID)
		if err == nil && controlsOBS(room, participantSessionID) && stream.ParticipantSessionID == participantSessionID {
			// This participant is the broadcaster of the active stream
			result.ActiveStream = &StreamInfo{
				StreamSessionID: stream.StreamSessionID,
				State:           stream.State,
			}
		} else if err != nil && !errors.Is(err, domain.ErrStreamNotActive) {
			slog.Error("unexpected error fetching stream on rejoin", "error", err)
		}
	}

	return result, nil
}

func (s *RoomService) MuteParticipant(ctx context.Context, roomID, requesterSessionID, targetPublicID string, mute bool) error {
	// Load room by ID
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return fmt.Errorf("get room: %w", err)
	}

	// Verify requester is the owner
	if room.OwnerSessionID != requesterSessionID {
		return domain.ErrNotOwner
	}

	target, err := s.participants.GetByPublicID(ctx, targetPublicID)
	if err != nil {
		return fmt.Errorf("get target participant: %w", err)
	}
	if target.ParticipantSessionID == requesterSessionID {
		return fmt.Errorf("cannot moderate yourself")
	}
	// Verify target is in the same room
	if target.RoomID != roomID {
		return fmt.Errorf("target participant is not in the specified room")
	}

	// Verify target is active (not left)
	if target.LeftAt != nil {
		return fmt.Errorf("target participant has left the room")
	}

	if target.MutedByOwner == mute {
		// A previous metadata RPC may have failed after SQLite committed.
		// Reconcile it without toggling a microphone again.
		return s.mirrorMute(ctx, roomID, targetPublicID, mute)
	}

	// Update muted_by_owner in database first (authoritative source)
	if err := s.participants.SetMutedByOwner(ctx, target.ParticipantSessionID, mute); err != nil {
		return fmt.Errorf("set muted_by_owner: %w", err)
	}

	// Check the participant and mute any published microphone on restriction.
	if err := s.lkRoomService.MuteParticipantTrack(ctx, roomID, targetPublicID, mute); err != nil {
		// Rollback DB to the authoritative prior value to maintain consistency
		if rbErr := s.participants.SetMutedByOwner(ctx, target.ParticipantSessionID, target.MutedByOwner); rbErr != nil {
			// participant_session_id is deliberately not logged: session ids
			// are bearer-equivalent credentials (see SECURITY.md).
			slog.Error("failed to rollback muted_by_owner after LiveKit mute failure",
				"room_id", roomID, "intended_mute", mute, "rollback_error", rbErr)
		}
		return fmt.Errorf("mute participant track: %w", err)
	}

	return s.mirrorMute(ctx, roomID, targetPublicID, mute)
}

func (s *RoomService) mirrorMute(ctx context.Context, roomID, targetPublicID string, mute bool) error {
	metadata := map[string]bool{"muted_by_owner": mute}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("marshal metadata: %w", err)
	}

	// Update participant metadata in LiveKit
	if err := s.lkRoomService.UpdateParticipantMetadata(ctx, roomID, targetPublicID, string(metadataJSON)); err != nil {
		return fmt.Errorf("update participant metadata: %w", err)
	}

	return nil
}

// KickParticipant removes a participant from the room at the owner's request.
// The owner cannot kick themselves and the target must belong to the same room.
// A target who has already left (including an earlier kick) is an idempotent
// success. Otherwise the participant is disconnected from LiveKit — an already
// absent participant is a success handled by the LiveKit adapter — and then the
// session row is marked kicked with left_at set in one statement. A kicked
// session is rejected on rejoin (domain.ErrParticipantKicked); re-entry is only
// possible through a fresh join with the invite token, which creates a new
// participant session.
func (s *RoomService) KickParticipant(ctx context.Context, roomID, requesterSessionID, targetPublicID string) error {
	// Load room by ID
	room, err := s.rooms.GetByID(ctx, roomID)
	if err != nil {
		return fmt.Errorf("get room: %w", err)
	}

	// Verify requester is the owner
	if room.OwnerSessionID != requesterSessionID {
		return domain.ErrNotOwner
	}

	target, err := s.participants.GetByPublicID(ctx, targetPublicID)
	if err != nil {
		return fmt.Errorf("get target participant: %w", err)
	}
	if target.ParticipantSessionID == requesterSessionID {
		return fmt.Errorf("cannot moderate yourself")
	}
	// Verify target is in the same room
	if target.RoomID != roomID {
		return fmt.Errorf("target participant is not in the specified room")
	}

	// Already left (normal leave or an earlier kick): idempotent success.
	if target.LeftAt != nil {
		return nil
	}

	// Disconnect the participant from LiveKit first. A participant that is
	// already absent from the LiveKit room is a success (the adapter treats a
	// missing participant as idempotent), so a stale target does not block.
	if err := s.lkRoomService.RemoveParticipant(ctx, roomID, targetPublicID); err != nil {
		return fmt.Errorf("remove participant: %w", err)
	}

	// Mark kicked and left in one statement (authoritative source).
	if err := s.participants.Kick(ctx, target.ParticipantSessionID); err != nil {
		return fmt.Errorf("kick participant: %w", err)
	}
	if stream, err := s.streams.GetActiveByRoom(ctx, roomID); err == nil && stream.ParticipantSessionID == target.ParticipantSessionID {
		if s.streamEnder.EndActiveStream(ctx, stream) != nil {
			slog.Warn("kicked broadcaster cleanup pending")
		}
	}

	return nil
}
