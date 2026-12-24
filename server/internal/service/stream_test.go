package service

import (
	"context"
	"errors"
	"testing"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func newRoomWithOwner(roomID, ownerID string) *domain.Room {
	return &domain.Room{
		RoomID:         roomID,
		Status:         "open",
		OwnerSessionID: ownerID,
	}
}

func TestStartStreamRequiresOwner(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	// nil ingress: reaching it would panic, proving the guard fires first.
	svc := NewStreamService(rooms, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "member-1"); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatal("slot must stay free after a rejected start")
	}
}

func TestStartStreamRejectsOccupiedSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("existing-stream")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	svc := NewStreamService(rooms, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); !errors.Is(err, domain.ErrStreamSlotOccupied) {
		t.Fatalf("expected ErrStreamSlotOccupied, got %v", err)
	}
	if *room.ActiveStreamSessionID != "existing-stream" {
		t.Fatal("occupied slot must not be overwritten")
	}
}

func TestStartStreamRequiresExistingRoom(t *testing.T) {
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{}}
	svc := NewStreamService(rooms, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "missing-room", "owner-1"); !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("expected ErrRoomNotFound, got %v", err)
	}
}

func TestStopStreamRequiresBroadcaster(t *testing.T) {
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {StreamSessionID: "s1", RoomID: "room-a", ParticipantSessionID: "broadcaster-1", State: "starting"},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": newRoomWithOwner("room-a", "owner-1")}}
	svc := NewStreamService(rooms, streams, nil, "")

	if err := svc.StopStream(context.Background(), "room-a", "member-1", "s1"); !errors.Is(err, domain.ErrNotBroadcaster) {
		t.Fatalf("expected ErrNotBroadcaster, got %v", err)
	}
	if len(streams.ended) != 0 {
		t.Fatal("a rejected stop must not end the stream")
	}
}

func TestStopStreamRejectsUnknownStream(t *testing.T) {
	svc := NewStreamService(&stubRoomRepo{}, &stubStreamRepo{}, nil, "")

	if err := svc.StopStream(context.Background(), "room-a", "broadcaster-1", "nope"); !errors.Is(err, domain.ErrStreamNotActive) {
		t.Fatalf("expected ErrStreamNotActive, got %v", err)
	}
}

func TestStopStreamEndsSessionAndFreesSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {StreamSessionID: "s1", RoomID: "room-a", ParticipantSessionID: "owner-1", State: "starting"},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	svc := NewStreamService(rooms, streams, nil, "")

	if err := svc.StopStream(context.Background(), "room-a", "owner-1", "s1"); err != nil {
		t.Fatalf("StopStream returned error: %v", err)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 to be ended, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be freed, got %v", *room.ActiveStreamSessionID)
	}
}
