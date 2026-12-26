package domain

import "errors"

var (
	ErrRoomNotFound        = errors.New("room not found")
	ErrRoomClosed          = errors.New("room is closed")
	ErrRoomFull            = errors.New("room is full")
	ErrRoomExpired         = errors.New("room has expired")
	ErrInvalidInviteToken  = errors.New("invalid invite token")
	ErrStreamSlotOccupied  = errors.New("stream slot is already occupied")
	ErrStreamNotActive     = errors.New("no active stream in room")
	ErrBroadcasterGone     = errors.New("broadcaster session is no longer active in the room")
	ErrNotBroadcaster      = errors.New("participant is not the broadcaster")
	ErrNotOwner            = errors.New("participant is not the room owner")
	ErrParticipantNotFound = errors.New("participant not found")
	ErrParticipantKicked   = errors.New("participant was kicked from the room")
	ErrMessageDuplicate    = errors.New("message with this client_message_id already exists")
	ErrMessageTooLong      = errors.New("message text exceeds 2000 characters")
	ErrMessageEmpty        = errors.New("message text is empty")
)
