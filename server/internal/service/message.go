package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

type MessageService struct {
	messages     repository.MessageRepository
	participants repository.ParticipantRepository
	maxPerRoom   int
}

func NewMessageService(messages repository.MessageRepository, participants repository.ParticipantRepository, maxPerRoom int) *MessageService {
	return &MessageService{messages: messages, participants: participants, maxPerRoom: maxPerRoom}
}

type SendMessageResult struct {
	MessageID   string `json:"message_id"`
	PersistedAt string `json:"persisted_at"`
}

func (s *MessageService) SendMessage(ctx context.Context, roomID, participantSessionID, clientMessageID, text string) (*SendMessageResult, error) {
	return s.SendWithReferences(ctx, roomID, participantSessionID, clientMessageID, text, "", "")
}

func (s *MessageService) SendWithReferences(ctx context.Context, roomID, participantSessionID, clientMessageID, text, reply, mention string) (*SendMessageResult, error) {
	if strings.TrimSpace(text) == "" {
		return nil, domain.ErrMessageEmpty
	}
	if utf8.RuneCountInString(text) > 2000 {
		return nil, domain.ErrMessageTooLong
	}

	// The sender must be a participant of this room and still active.
	participant, err := s.participants.GetByID(ctx, participantSessionID)
	if err != nil {
		return nil, fmt.Errorf("get participant: %w", err)
	}
	if participant.RoomID != roomID || participant.LeftAt != nil || participant.Kicked {
		return nil, domain.ErrParticipantNotFound
	}

	now := time.Now().UTC()
	msg := &domain.ChatMessage{
		ReplyTo: reply, Mention: mention,
		MessageID:            uuid.New().String(),
		RoomID:               roomID,
		ParticipantSessionID: participantSessionID,
		ClientMessageID:      clientMessageID,
		Text:                 text,
		CreatedAt:            now,
	}

	if err := s.messages.Create(ctx, msg); errors.Is(err, domain.ErrMessageDuplicate) {
		id, at, err := s.messages.MatchRetry(ctx, msg)
		if err != nil {
			return nil, fmt.Errorf("confirm message retry: %w", err)
		}
		return &SendMessageResult{MessageID: id, PersistedAt: at.UTC().Format(time.RFC3339)}, nil
	} else if err != nil {
		return nil, err
	}

	// Enforce max messages per room (only when limit is exceeded)
	count, err := s.messages.CountByRoom(ctx, roomID)
	if err == nil && count > s.maxPerRoom {
		if _, err := s.messages.DeleteOlderThan(ctx, roomID, s.maxPerRoom); err != nil {
			slog.Error("failed to enforce message limit", "room_id", roomID, "error", err)
		}
	}

	return &SendMessageResult{
		MessageID:   msg.MessageID,
		PersistedAt: now.Format(time.RFC3339),
	}, nil
}

func (s *MessageService) Chat(ctx context.Context, roomID string, c domain.ChatCommand) (domain.ChatPage, error) {
	var empty domain.ChatPage
	if c.Session == "" {
		return empty, domain.ErrChatAccess
	}
	if c.Limit <= 0 || c.Limit > 100 {
		c.Limit = 100
	}
	switch c.Action {
	case "history", "sync", "pin":
	case "search", "edit":
		c.Text = strings.TrimSpace(c.Text)
		if c.Text == "" || utf8.RuneCountInString(c.Text) > 2000 {
			return empty, domain.ErrChatAction
		}
	case "react":
		if c.Enabled == nil {
			return empty, domain.ErrChatAction
		}
		switch c.Emoji {
		case "👍", "❤️", "😂", "😮", "😢", "👏":
		default:
			return empty, domain.ErrChatAction
		}
	case "delete", "context":
	default:
		return empty, domain.ErrChatAction
	}
	return s.messages.Chat(ctx, roomID, c)
}
