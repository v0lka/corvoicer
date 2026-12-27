package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

type StreamHandler struct {
	streamService *service.StreamService
}

func NewStreamHandler(streamService *service.StreamService) *StreamHandler {
	return &StreamHandler{streamService: streamService}
}

func (h *StreamHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/stream/delegation", h.Delegation)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/stream/start", h.StartStream)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/stream/stop", h.StopStream)
}

type startStreamRequest struct {
	Version              *int64 `json:"version,omitempty"`
	ParticipantSessionID string `json:"participant_session_id"`
}

func (h *StreamHandler) StartStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	roomID := r.PathValue("room_id")

	var req startStreamRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_SESSION_ID", "participant_session_id is required")
		return
	}

	result, err := h.streamService.StartWithVersion(r.Context(), roomID, req.ParticipantSessionID, req.Version)
	if errors.Is(err, domain.ErrBroadcastVersion) {
		api.WriteError(w, 409, "BROADCAST_CHANGED", "refresh broadcast rights")
		return
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotOwner) {
			api.WriteError(w, http.StatusForbidden, "NOT_OWNER", "broadcast permission required")
			return
		}
		if errors.Is(err, domain.ErrRoomClosed) {
			api.WriteError(w, http.StatusGone, "ROOM_UNAVAILABLE", "room is no longer available")
			return
		}
		if errors.Is(err, domain.ErrRoomExpired) {
			api.WriteError(w, http.StatusGone, "ROOM_EXPIRED", "room has expired")
			return
		}
		if errors.Is(err, domain.ErrStreamSlotOccupied) {
			api.WriteError(w, http.StatusConflict, "STREAM_SLOT_OCCUPIED", "another stream is already active in this room")
			return
		}
		if errors.Is(err, domain.ErrBroadcasterGone) {
			api.WriteError(w, http.StatusConflict, "BROADCASTER_GONE", "the broadcaster left the room during stream start; the stream was aborted")
			return
		}
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
			return
		}
		slog.Error("failed to start stream", "room_id", roomID, "error", err)
		api.WriteError(w, http.StatusInternalServerError, "START_STREAM_FAILED", "failed to start stream")
		return
	}

	api.WriteJSON(w, http.StatusOK, result)
}

type stopStreamRequest struct {
	ParticipantSessionID string `json:"participant_session_id"`
	StreamSessionID      string `json:"stream_session_id"`
}

type stopStreamResponse struct {
	Stopped bool `json:"stopped"`
}

func (h *StreamHandler) StopStream(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")

	var req stopStreamRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" || req.StreamSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_FIELDS", "participant_session_id and stream_session_id are required")
		return
	}

	if err := h.streamService.StopStream(r.Context(), roomID, req.ParticipantSessionID, req.StreamSessionID); err != nil {
		if errors.Is(err, domain.ErrNotBroadcaster) {
			api.WriteError(w, http.StatusForbidden, "NOT_BROADCASTER", "only the broadcaster can stop the stream")
			return
		}
		if errors.Is(err, domain.ErrStreamNotActive) {
			api.WriteError(w, http.StatusNotFound, "STREAM_NOT_FOUND", "stream session not found")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "STOP_STREAM_FAILED", "failed to stop stream")
		return
	}

	api.WriteJSON(w, http.StatusOK, stopStreamResponse{Stopped: true})
}

func (h *StreamHandler) Delegation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var c service.DelegationCommand
	if err := api.DecodeJSON(w, r, &c); err != nil {
		api.WriteDecodeError(w, err)
		return
	}
	roomID := r.PathValue("room_id")
	if len(roomID) > 64 || c.Session == "" || len(c.Session) > 64 || len(c.Target) > 64 || (c.Action == "offer") != (c.Target != "") ||
		(c.Action != "sync" && c.Version == nil) || (c.Version != nil && *c.Version < 0) {
		api.WriteError(w, 400, "BROADCAST_ACTION", "invalid broadcast command")
		return
	}
	view, err := h.streamService.Delegation(r.Context(), roomID, c)
	switch {
	case errors.Is(err, domain.ErrRoomClosed):
		api.WriteError(w, 410, "ROOM_UNAVAILABLE", "room unavailable")
	case errors.Is(err, domain.ErrRoomNotFound), errors.Is(err, domain.ErrBroadcastAccess):
		api.WriteError(w, 403, "BROADCAST_ACCESS", "broadcast access denied")
	case errors.Is(err, domain.ErrBroadcastAction):
		api.WriteError(w, 400, "BROADCAST_ACTION", "invalid broadcast command")
	case errors.Is(err, domain.ErrBroadcastVersion):
		api.WriteError(w, 409, "BROADCAST_CHANGED", "refresh broadcast rights")
	case errors.Is(err, domain.ErrStreamSlotOccupied):
		api.WriteError(w, 409, "STREAM_SLOT_OCCUPIED", "stop the existing broadcast first")
	case err != nil:
		api.WriteError(w, 500, "BROADCAST_FAILED", "broadcast request failed")
	default:
		api.WriteJSON(w, 200, view)
	}
}
