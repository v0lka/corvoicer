package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

type MessageHandler struct {
	messageService *service.MessageService
}

func NewMessageHandler(messageService *service.MessageService) *MessageHandler {
	return &MessageHandler{messageService: messageService}
}

func (h *MessageHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/messages", h.SendMessage)
	mux.HandleFunc("GET /api/v1/rooms/{room_id}/messages", func(w http.ResponseWriter, _ *http.Request) {
		api.WriteError(w, http.StatusGone, "UPDATE_REQUIRED", "reload the application")
	})
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/chat", h.Chat)
}

type sendMessageRequest struct {
	ReplyTo              string `json:"reply_to"`
	Mention              string `json:"mention_id"`
	ParticipantSessionID string `json:"participant_session_id"`
	ClientMessageID      string `json:"client_message_id"`
	Text                 string `json:"text"`
}

func (h *MessageHandler) SendMessage(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("room_id")

	var req sendMessageRequest
	if err := api.DecodeJSON(w, r, &req); err != nil {
		api.WriteDecodeError(w, err)
		return
	}

	if req.ParticipantSessionID == "" || req.ClientMessageID == "" {
		api.WriteError(w, http.StatusBadRequest, "MISSING_FIELDS", "participant_session_id and client_message_id are required")
		return
	}

	result, err := h.messageService.SendWithReferences(r.Context(), roomID, req.ParticipantSessionID, req.ClientMessageID, req.Text, req.ReplyTo, req.Mention)
	if err != nil {
		if errors.Is(err, domain.ErrChatAccess) {
			api.WriteError(w, 403, "CHAT_ACCESS", "chat access denied")
			return
		}
		if errors.Is(err, domain.ErrParticipantNotFound) {
			api.WriteError(w, http.StatusNotFound, "PARTICIPANT_NOT_FOUND", "participant not found")
			return
		}
		if errors.Is(err, domain.ErrMessageDuplicate) {
			api.WriteError(w, http.StatusConflict, "MESSAGE_ID_CONFLICT", "message ID already in use")
			return
		}
		if errors.Is(err, domain.ErrMessageTooLong) {
			api.WriteError(w, http.StatusBadRequest, "INVALID_MESSAGE", "message text must be 1-2000 characters")
			return
		}
		if errors.Is(err, domain.ErrMessageEmpty) {
			api.WriteError(w, http.StatusBadRequest, "INVALID_MESSAGE", "message text is empty")
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "SEND_FAILED", "failed to persist message")
		return
	}

	api.WriteJSON(w, http.StatusCreated, result)
}

func (h *MessageHandler) Chat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var cmd domain.ChatCommand
	if err := api.DecodeJSON(w, r, &cmd); err != nil {
		api.WriteDecodeError(w, err)
		return
	}
	roomID := r.PathValue("room_id")
	page, err := h.messageService.Chat(r.Context(), roomID, cmd)
	switch {
	case errors.Is(err, domain.ErrChatAccess):
		api.WriteError(w, 403, "CHAT_ACCESS", "chat access denied")
	case errors.Is(err, domain.ErrChatAction):
		api.WriteError(w, 400, "CHAT_ACTION", "invalid chat command")
	case err != nil:
		slog.Error("chat command failed", "room_id", roomID, "error", err)
		api.WriteError(w, 500, "CHAT_FAILED", "chat unavailable")
	default:
		api.WriteJSON(w, 200, page)
	}
}
