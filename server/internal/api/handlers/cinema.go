package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

func Cinema(cinema *service.CinemaService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var cmd service.CinemaCommand
		if err := api.DecodeJSON(w, r, &cmd); err != nil {
			api.WriteDecodeError(w, err)
			return
		}
		roomID := r.PathValue("room_id")
		if len(roomID) != 36 || uuid.Validate(roomID) != nil || len(cmd.ParticipantSessionID) != 36 || uuid.Validate(cmd.ParticipantSessionID) != nil {
			api.WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "valid room and session IDs required")
			return
		}
		view, err := cinema.Execute(r.Context(), roomID, cmd)
		switch {
		case err == nil:
			api.WriteJSON(w, http.StatusOK, view)
		case errors.Is(err, domain.ErrCinemaAction):
			api.WriteError(w, http.StatusBadRequest, "INVALID_CINEMA_ACTION", "invalid cinema command")
		case errors.Is(err, domain.ErrNotOwner):
			api.WriteError(w, http.StatusForbidden, "NOT_OWNER", "owner required")
		case errors.Is(err, domain.ErrCinemaAccess), errors.Is(err, domain.ErrRoomNotFound):
			api.WriteError(w, http.StatusForbidden, "CINEMA_ACCESS", "active membership required")
		case errors.Is(err, domain.ErrRoomExpired), errors.Is(err, domain.ErrRoomClosed):
			api.WriteError(w, http.StatusGone, "ROOM_UNAVAILABLE", "room unavailable")
		case errors.Is(err, domain.ErrCinemaMode):
			api.WriteError(w, http.StatusConflict, "CINEMA_MODE", "cinema mode required")
		case errors.Is(err, domain.ErrCinemaVersion):
			api.WriteError(w, http.StatusConflict, "CINEMA_VERSION", "refresh cinema state")
		case errors.Is(err, domain.ErrCinemaPhase):
			api.WriteError(w, http.StatusConflict, "CINEMA_PHASE", "action unavailable")
		case errors.Is(err, domain.ErrCinemaPending):
			api.WriteError(w, http.StatusConflict, "CINEMA_PENDING", "confirmation required")
		default:
			slog.Error("cinema command failed", "room_id", roomID, "error", err)
			api.WriteError(w, http.StatusInternalServerError, "CINEMA_FAILED", "cinema unavailable")
		}
	}
}
