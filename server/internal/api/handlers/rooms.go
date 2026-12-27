package handlers

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/config"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

type RoomHandler struct {
	roomService *service.RoomService
	livekit     LiveKitTokenIssuer
	adminKeys   config.AdminKeys
}

type LiveKitTokenIssuer interface {
	GenerateToken(roomID string, participantID string, displayName string, muted bool) (string, error)
	GetURL() string
}

func NewRoomHandler(roomService *service.RoomService, livekit LiveKitTokenIssuer, adminKeys config.AdminKeys) *RoomHandler {
	return &RoomHandler{roomService: roomService, livekit: livekit, adminKeys: adminKeys}
}

func (h *RoomHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/rooms", h.CreateRoom)
	mux.HandleFunc("POST /api/v1/rooms/preview", h.PreviewRoom)
	mux.HandleFunc("POST /api/v1/rooms/join", h.JoinRoom)
	mux.HandleFunc("POST /api/v1/rooms/rejoin", h.RejoinRoom)
	mux.HandleFunc("GET /api/v1/rooms/{room_id}", h.GetRoom)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/leave", h.LeaveRoom)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/close", h.CloseRoom)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/participants/{public_id}/mute", h.MuteParticipant)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/participants/{public_id}/kick", h.KickParticipant)
	mux.HandleFunc("POST /api/v1/auth/validate-admin-token", h.ValidateAdminToken)
}

type createRoomRequest struct {
	Name             string  `json:"name"`
	Mode             *string `json:"mode"`
	OwnerDisplayName string  `json:"owner_display_name"`
	AdminToken       string  `json:"admin_token"`
}

type createRoomResponse struct {
	Name           string `json:"name"`
	Mode           string `json:"mode"`
	ExpiresAt      string `json:"expires_at"`
	RoomID         string `json:"room_id"`
	InviteToken    string `json:"invite_token"`
	InviteURL      string `json:"invite_url"`
	OwnerSessionID string `json:"owner_session_id"`
	LiveKitToken   string `json:"livekit_token"`
	LiveKitURL     string `json:"livekit_url"`
}

func (h *RoomHandler) CreateRoom(w http.ResponseWriter, r *http.Request) {
	mode := domain.ModeStream
	req := createRoomRequest{Mode: &mode}
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	req.OwnerDisplayName = strings.TrimSpace(req.OwnerDisplayName)
	if req.OwnerDisplayName == "" || utf8.RuneCountInString(req.OwnerDisplayName) > 50 {
		api.WriteError(w, http.StatusBadRequest, "INVALID_DISPLAY_NAME", "display_name must be 1-50 characters")
		return
	}

	if !h.adminKeys.Valid(req.AdminToken) {
		api.WriteError(w, http.StatusForbidden, "INVALID_ADMIN_TOKEN", "invalid admin token")
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(req.Name) > 80 || strings.ContainsRune(req.Name, 0) {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ROOM_NAME", "room name must contain at most 80 characters")
		return
	}
	if req.Mode == nil || (*req.Mode != domain.ModeStream && *req.Mode != domain.ModeCinema) {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ROOM_MODE", "mode must be stream or cinema")
		return
	}
	result, err := h.roomService.CreateRoom(r.Context(), req.OwnerDisplayName, req.Name, *req.Mode)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, "CREATE_ROOM_FAILED", "failed to create room")
		return
	}

	lkToken, err := h.livekit.GenerateToken(result.RoomID, result.PublicID, req.OwnerDisplayName, false)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, "TOKEN_GENERATION_FAILED", "failed to generate LiveKit token")
		return
	}

	api.WriteJSON(w, http.StatusCreated, createRoomResponse{
		Name:           result.Name,
		Mode:           result.Mode,
		ExpiresAt:      api.FormatTime(result.ExpiresAt),
		RoomID:         result.RoomID,
		InviteToken:    result.InviteToken,
		InviteURL:      result.InviteURL,
		OwnerSessionID: result.OwnerSessionID,
		LiveKitToken:   lkToken,
		LiveKitURL:     h.livekit.GetURL(),
	})
}

func (h *RoomHandler) PreviewRoom(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		InviteToken string `json:"invite_token"`
	}
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}
	if len(req.InviteToken) == 0 || len(req.InviteToken) > 512 {
		api.WriteError(w, http.StatusBadRequest, "INVALID_TOKEN", "invitation required")
		return
	}
	result, err := h.roomService.PreviewRoom(r.Context(), req.InviteToken)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidInviteToken), errors.Is(err, domain.ErrRoomNotFound):
			api.WriteError(w, http.StatusUnauthorized, "INVALID_TOKEN", "invalid or expired invite token")
		case errors.Is(err, domain.ErrRoomClosed), errors.Is(err, domain.ErrRoomExpired):
			api.WriteError(w, http.StatusGone, "ROOM_UNAVAILABLE", "room is no longer available")
		default:
			api.WriteError(w, http.StatusInternalServerError, "PREVIEW_FAILED", "failed to preview room")
		}
		return
	}
	api.WriteJSON(w, http.StatusOK, result)
}

type joinRoomRequest struct {
	InviteToken string `json:"invite_token"`
	DisplayName string `json:"display_name"`
}

type joinRoomResponse struct {
	Name                 string      `json:"name"`
	Mode                 string      `json:"mode"`
	ExpiresAt            string      `json:"expires_at"`
	RoomID               string      `json:"room_id"`
	ParticipantSessionID string      `json:"participant_session_id"`
	LiveKitToken         string      `json:"livekit_token"`
	LiveKitURL           string      `json:"livekit_url"`
	Role                 string      `json:"role"`
	MutedByOwner         bool        `json:"muted_by_owner"`
	ActiveStream         *streamInfo `json:"active_stream,omitempty"`
}

func (h *RoomHandler) JoinRoom(w http.ResponseWriter, r *http.Request) {
	var req joinRoomRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.InviteToken == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_TOKEN", "invite_token is required")
		return
	}
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.DisplayName == "" || utf8.RuneCountInString(req.DisplayName) > 50 {
		api.WriteError(w, http.StatusBadRequest, "INVALID_DISPLAY_NAME", "display_name must be 1-50 characters")
		return
	}

	result, err := h.roomService.JoinRoom(r.Context(), req.InviteToken, req.DisplayName)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidInviteToken) {
			api.WriteError(w, http.StatusUnauthorized, "INVALID_TOKEN", "invalid or expired invite token")
			return
		}
		if errors.Is(err, domain.ErrRoomClosed) || errors.Is(err, domain.ErrRoomExpired) {
			api.WriteError(w, http.StatusGone, "ROOM_UNAVAILABLE", "room is no longer available")
			return
		}
		if errors.Is(err, domain.ErrRoomFull) {
			api.WriteError(w, http.StatusConflict, "ROOM_FULL", "room has reached maximum participants")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "JOIN_FAILED", "failed to join room")
		return
	}

	lkToken, err := h.livekit.GenerateToken(result.RoomID, result.PublicID, req.DisplayName, false)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, "TOKEN_GENERATION_FAILED", "failed to generate LiveKit token")
		return
	}

	resp := joinRoomResponse{
		Name:                 result.Name,
		Mode:                 result.Mode,
		ExpiresAt:            api.FormatTime(result.ExpiresAt),
		RoomID:               result.RoomID,
		ParticipantSessionID: result.ParticipantSessionID,
		LiveKitToken:         lkToken,
		LiveKitURL:           h.livekit.GetURL(),
		Role:                 result.Role,
		MutedByOwner:         false,
	}
	if result.ActiveStream != nil {
		resp.ActiveStream = &streamInfo{
			StreamSessionID: result.ActiveStream.StreamSessionID,
			State:           result.ActiveStream.State,
		}
	}
	api.WriteJSON(w, http.StatusOK, resp)
}

type rejoinRoomRequest struct {
	ParticipantSessionID string `json:"participant_session_id"`
}

type rejoinRoomResponse struct {
	Name                 string      `json:"name"`
	Mode                 string      `json:"mode"`
	ExpiresAt            string      `json:"expires_at"`
	RoomID               string      `json:"room_id"`
	ParticipantSessionID string      `json:"participant_session_id"`
	LiveKitToken         string      `json:"livekit_token"`
	LiveKitURL           string      `json:"livekit_url"`
	Role                 string      `json:"role"`
	DisplayName          string      `json:"display_name"`
	MutedByOwner         bool        `json:"muted_by_owner"`
	ActiveStream         *streamInfo `json:"active_stream,omitempty"`
}

type streamInfo struct {
	StreamSessionID string `json:"stream_session_id"`
	State           string `json:"state"`
}

func (h *RoomHandler) RejoinRoom(w http.ResponseWriter, r *http.Request) {
	var req rejoinRoomRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_SESSION_ID", "participant_session_id is required")
		return
	}

	result, err := h.roomService.RejoinRoom(r.Context(), req.ParticipantSessionID)
	if err != nil {
		if errors.Is(err, domain.ErrParticipantNotFound) {
			api.WriteError(w, http.StatusNotFound, "PARTICIPANT_NOT_FOUND", "participant not found")
			return
		}
		if errors.Is(err, domain.ErrParticipantKicked) {
			api.WriteError(w, http.StatusForbidden, "PARTICIPANT_KICKED", "participant was kicked from the room")
			return
		}
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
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
		if errors.Is(err, domain.ErrRoomFull) {
			api.WriteError(w, http.StatusConflict, "ROOM_FULL", "room has reached maximum participants")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "REJOIN_FAILED", "failed to rejoin room")
		return
	}

	lkToken, err := h.livekit.GenerateToken(result.RoomID, result.PublicID, result.DisplayName, result.MutedByOwner)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, "TOKEN_GENERATION_FAILED", "failed to generate LiveKit token")
		return
	}

	resp := rejoinRoomResponse{
		Name:                 result.Name,
		Mode:                 result.Mode,
		ExpiresAt:            api.FormatTime(result.ExpiresAt),
		RoomID:               result.RoomID,
		ParticipantSessionID: result.ParticipantSessionID,
		LiveKitToken:         lkToken,
		LiveKitURL:           h.livekit.GetURL(),
		Role:                 result.Role,
		DisplayName:          result.DisplayName,
		MutedByOwner:         result.MutedByOwner,
	}
	if result.ActiveStream != nil {
		resp.ActiveStream = &streamInfo{
			StreamSessionID: result.ActiveStream.StreamSessionID,
			State:           result.ActiveStream.State,
		}
	}
	api.WriteJSON(w, http.StatusOK, resp)
}

func (h *RoomHandler) GetRoom(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")
	if roomID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_ROOM_ID", "room_id is required")
		return
	}

	info, err := h.roomService.GetRoomInfo(r.Context(), roomID)
	if err != nil {
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "GET_ROOM_FAILED", "failed to get room info")
		return
	}

	api.WriteJSON(w, http.StatusOK, info)
}

type leaveRoomRequest struct {
	ParticipantSessionID string `json:"participant_session_id"`
}

type leaveRoomResponse struct {
	Left bool `json:"left"`
}

func (h *RoomHandler) LeaveRoom(w http.ResponseWriter, r *http.Request) {
	var req leaveRoomRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_SESSION_ID", "participant_session_id is required")
		return
	}

	if err := h.roomService.LeaveRoom(r.Context(), req.ParticipantSessionID); err != nil {
		if errors.Is(err, domain.ErrParticipantNotFound) {
			api.WriteError(w, http.StatusNotFound, "PARTICIPANT_NOT_FOUND", "participant not found")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "LEAVE_FAILED", "failed to leave room")
		return
	}

	api.WriteJSON(w, http.StatusOK, leaveRoomResponse{Left: true})
}

type closeRoomRequest struct {
	ParticipantSessionID string `json:"participant_session_id"`
}

type closeRoomResponse struct {
	Closed bool `json:"closed"`
}

func (h *RoomHandler) CloseRoom(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")
	if roomID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_ROOM_ID", "room_id is required")
		return
	}

	var req closeRoomRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_SESSION_ID", "participant_session_id is required")
		return
	}

	result, err := h.roomService.CloseRoom(r.Context(), roomID, req.ParticipantSessionID)
	if err != nil {
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
			return
		}
		if errors.Is(err, domain.ErrNotOwner) {
			api.WriteError(w, http.StatusForbidden, "NOT_OWNER", "only room owner can close the room")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "CLOSE_ROOM_FAILED", "failed to close room")
		return
	}

	api.WriteJSON(w, http.StatusOK, closeRoomResponse{Closed: result.Closed})
}

type validateAdminTokenRequest struct {
	AdminToken string `json:"admin_token"`
}

type validateAdminTokenResponse struct {
	Valid bool `json:"valid"`
}

func (h *RoomHandler) ValidateAdminToken(w http.ResponseWriter, r *http.Request) {
	var req validateAdminTokenRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	valid := h.adminKeys.Valid(req.AdminToken)
	api.WriteJSON(w, http.StatusOK, validateAdminTokenResponse{Valid: valid})
}

type muteParticipantRequest struct {
	ParticipantSessionID string `json:"participant_session_id"` // requester
	Muted                bool   `json:"muted"`
}

type muteResponse struct {
	OK bool `json:"ok"`
}

func (h *RoomHandler) MuteParticipant(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")
	if roomID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_ROOM_ID", "room_id is required")
		return
	}

	targetPublicID := r.PathValue("public_id")
	if targetPublicID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_PARTICIPANT_ID", "public_id is required")
		return
	}

	var req muteParticipantRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_REQUESTER_ID", "participant_session_id (requester) is required")
		return
	}

	if err := h.roomService.MuteParticipant(r.Context(), roomID, req.ParticipantSessionID, targetPublicID, req.Muted); err != nil {
		if errors.Is(err, domain.ErrNotOwner) {
			api.WriteError(w, http.StatusForbidden, "NOT_OWNER", "only room owner can mute participants")
			return
		}
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
			return
		}
		if errors.Is(err, domain.ErrParticipantNotFound) {
			api.WriteError(w, http.StatusNotFound, "PARTICIPANT_NOT_FOUND", "participant not found")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "MUTE_FAILED", "failed to mute participant")
		return
	}

	api.WriteJSON(w, http.StatusOK, muteResponse{OK: true})
}

type kickParticipantRequest struct {
	ParticipantSessionID string `json:"participant_session_id"` // requester
}

type kickResponse struct {
	Kicked bool `json:"kicked"`
}

func (h *RoomHandler) KickParticipant(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")
	if roomID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_ROOM_ID", "room_id is required")
		return
	}

	targetPublicID := r.PathValue("public_id")
	if targetPublicID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_PARTICIPANT_ID", "public_id is required")
		return
	}

	var req kickParticipantRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_REQUESTER_ID", "participant_session_id (requester) is required")
		return
	}

	if err := h.roomService.KickParticipant(r.Context(), roomID, req.ParticipantSessionID, targetPublicID); err != nil {
		if errors.Is(err, domain.ErrNotOwner) {
			api.WriteError(w, http.StatusForbidden, "NOT_OWNER", "only room owner can kick participants")
			return
		}
		if errors.Is(err, domain.ErrRoomNotFound) {
			api.WriteError(w, http.StatusNotFound, "ROOM_NOT_FOUND", "room not found")
			return
		}
		if errors.Is(err, domain.ErrParticipantNotFound) {
			api.WriteError(w, http.StatusNotFound, "PARTICIPANT_NOT_FOUND", "participant not found")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "KICK_FAILED", "failed to kick participant")
		return
	}

	api.WriteJSON(w, http.StatusOK, kickResponse{Kicked: true})
}
