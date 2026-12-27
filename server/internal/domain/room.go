package domain

import "time"

const (
	ModeStream = "stream"
	ModeCinema = "cinema"
)

type Room struct {
	BroadcastState        string    `json:"-"`
	DelegateSessionID     string    `json:"-"`
	BroadcastVersion      int64     `json:"-"`
	Name                  string    `json:"name"`
	Mode                  string    `json:"mode"`
	RoomID                string    `json:"room_id"`
	InviteTokenHash       string    `json:"-"`
	Status                string    `json:"status"`
	OwnerSessionID        string    `json:"owner_session_id"`
	ActiveStreamSessionID *string   `json:"active_stream_session_id"`
	CreatedAt             time.Time `json:"created_at"`
	ExpiresAt             time.Time `json:"expires_at"`
}
