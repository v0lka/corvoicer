package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type DelegationCommand struct {
	Session string `json:"participant_session_id"`
	Action  string `json:"action"`
	Target  string `json:"target_id,omitempty"`
	Version *int64 `json:"version,omitempty"`
}

type DelegationView struct {
	State        string `json:"state"`
	Version      int64  `json:"version"`
	Target       string `json:"target_id"`
	Name         string `json:"target_name"`
	Selected     bool   `json:"selected"`
	CanBroadcast bool   `json:"can_broadcast"`
	Occupied     bool   `json:"occupied"`
	OwnStream    string `json:"own_stream_id"`
}

func controlsOBS(room *domain.Room, actor string) bool {
	switch room.BroadcastState {
	case "owner", "":
		return room.OwnerSessionID == actor
	case "accepted":
		return room.DelegateSessionID == actor
	default:
		return false
	}
}

func (s *StreamService) Delegation(ctx context.Context, roomID string, c DelegationCommand) (DelegationView, error) {
	var view DelegationView
	var stopID string
	err := s.rooms.UpdateBroadcast(ctx, roomID, func(room *domain.Room, people []domain.ParticipantSession) error {
		if room.Status != "open" || !time.Now().Before(room.ExpiresAt) {
			return domain.ErrRoomClosed
		}
		var active bool
		var target string
		for _, p := range people {
			if p.ParticipantSessionID == c.Session {
				active = true
			}
			if p.PublicID == c.Target && p.Role == "member" {
				target = p.ParticipantSessionID
			}
		}
		if !active {
			return domain.ErrBroadcastAccess
		}
		if c.Action != "sync" {
			if c.Version == nil || *c.Version != room.BroadcastVersion {
				return domain.ErrBroadcastVersion
			}
			if err := assign(room, c, target); err != nil {
				return err
			}
			room.BroadcastVersion++
			if room.BroadcastState == "revoking" {
				stopID = *room.ActiveStreamSessionID
			}
		}
		view = DelegationView{State: room.BroadcastState, Version: room.BroadcastVersion, Selected: room.DelegateSessionID == c.Session, CanBroadcast: controlsOBS(room, c.Session), Occupied: room.ActiveStreamSessionID != nil}
		if view.CanBroadcast && view.Occupied {
			view.OwnStream = *room.ActiveStreamSessionID
		}
		for _, p := range people {
			if p.ParticipantSessionID == room.DelegateSessionID {
				view.Target = p.PublicID
				view.Name = p.DisplayName
			}
		}
		return nil
	})
	if err != nil || stopID == "" {
		return view, err
	}
	// Invalidate rights before attempting remote cleanup. If creation is still
	// in flight, its post-insert check owns teardown. Never stop a newer slot.
	if s.finishSlot(ctx, stopID) != nil {
		return view, nil
	}
	return s.Delegation(ctx, roomID, DelegationCommand{Action: "sync", Session: c.Session})
}

func assign(room *domain.Room, c DelegationCommand, target string) error {
	switch c.Action {
	case "offer":
		if c.Session != room.OwnerSessionID || target == "" || target == c.Session {
			return domain.ErrBroadcastAccess
		}
		if room.ActiveStreamSessionID != nil {
			return domain.ErrStreamSlotOccupied
		}
		if room.BroadcastState != "owner" {
			return domain.ErrBroadcastVersion
		}
		room.BroadcastState, room.DelegateSessionID = "pending", target
	case "accept", "decline":
		if c.Session != room.DelegateSessionID {
			return domain.ErrBroadcastAccess
		}
		if room.BroadcastState != "pending" {
			return domain.ErrBroadcastVersion
		}
		if c.Action == "accept" {
			room.BroadcastState = "accepted"
		} else {
			room.BroadcastState, room.DelegateSessionID = "owner", ""
		}
	case "revoke":
		if c.Session != room.OwnerSessionID {
			return domain.ErrBroadcastAccess
		}
		if room.BroadcastState != "pending" && room.BroadcastState != "accepted" {
			return domain.ErrBroadcastVersion
		}
		room.BroadcastState, room.DelegateSessionID = "owner", ""
		if room.ActiveStreamSessionID != nil {
			room.BroadcastState = "revoking"
		}
	default:
		return domain.ErrBroadcastAction
	}
	return nil
}

func (s *StreamService) finishSlot(ctx context.Context, id string) error {
	stream, err := s.streams.GetByID(ctx, id)
	if err != nil {
		return err
	}
	return s.EndActiveStream(ctx, stream)
}

type pendingStops interface {
	PendingStops(context.Context) ([]string, error)
}

// Only the single retirement worker may sweep an interrupted claim.
// While it holds the slot, no newer Ingress can be created for this room.
func (s *StreamService) retryStop(ctx context.Context, id string) error {
	stream, err := s.streams.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if stream.State != "recovering" {
		return s.EndActiveStream(ctx, stream)
	}
	room, err := s.rooms.GetByID(ctx, stream.RoomID)
	if err != nil {
		return err
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != id {
		// The slot was already released while the row stayed `recovering`
		// (End failed after a successful clear). A newer broadcast may own the
		// room now, so retire no Ingress; only close the orphaned row.
		return s.streams.End(ctx, stream.StreamSessionID)
	}
	if err = s.ingress.RetireRoomIngress(ctx, room.RoomID); err != nil {
		return err
	}
	return s.releasePreparation(ctx, room.RoomID, id)
}

func (s *StreamService) RetryStops(ctx context.Context, source pendingStops) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		ids, err := source.PendingStops(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("cannot list pending broadcast stops", "error", err)
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			if retryErr := s.retryStop(ctx, id); retryErr != nil {
				slog.Warn("broadcast stop still pending", "stream_id", id, "error", retryErr)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
