package domain

import "time"

type ChatMessage struct {
	ReplyTo, Mention     string    `json:"-"`
	MessageID            string    `json:"message_id"`
	RoomID               string    `json:"room_id"`
	ParticipantSessionID string    `json:"-"`
	ClientMessageID      string    `json:"client_message_id"`
	Text                 string    `json:"text"`
	CreatedAt            time.Time `json:"created_at"`
}
