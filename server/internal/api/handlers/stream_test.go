package handlers

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

type fakeIngressManager struct {
	createErr error
	deleted   []string
}

func (f *fakeIngressManager) CreateWHIPIngress(ctx context.Context, roomID string) (*lk.IngressResult, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	return &lk.IngressResult{
		IngressID:           "ing-1",
		StreamKey:           "stream-key",
		URL:                 "https://whip.test/" + roomID,
		ParticipantIdentity: lk.StreamIdentityPrefix + roomID,
	}, nil
}

func (f *fakeIngressManager) DeleteIngress(ctx context.Context, ingressID string) error {
	f.deleted = append(f.deleted, ingressID)
	return nil
}

func newTestStreamMux(rooms *memRoomRepo, participants *memParticipantRepo, ingress *fakeIngressManager) *http.ServeMux {
	svc := service.NewStreamService(rooms, participants, &memStreamRepo{}, ingress, "")
	mux := http.NewServeMux()
	NewStreamHandler(svc).Register(mux)
	return mux
}

func TestStartStreamHandlerOccupiedSlotReturns409(t *testing.T) {
	existing := "existing-stream"
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {
			RoomID:                "room-1",
			Status:                "open",
			OwnerSessionID:        "owner-1",
			ExpiresAt:             time.Now().UTC().Add(time.Hour),
			ActiveStreamSessionID: &existing,
		},
	}}
	mux := newTestStreamMux(rooms, &memParticipantRepo{}, &fakeIngressManager{})

	rec := postJSON(t, mux, "/api/v1/rooms/room-1/stream/start", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("occupied slot: want status %d, got %d (body: %s)", http.StatusConflict, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "STREAM_SLOT_OCCUPIED" {
		t.Fatalf("occupied slot: want error code STREAM_SLOT_OCCUPIED, got %q", code)
	}
	if rooms.rooms["room-1"].ActiveStreamSessionID == nil || *rooms.rooms["room-1"].ActiveStreamSessionID != "existing-stream" {
		t.Fatal("occupied slot must not be overwritten")
	}
}

func TestStartStreamHandlerClosedRoomReturns410(t *testing.T) {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {RoomID: "room-1", Status: "closed", OwnerSessionID: "owner-1"},
	}}
	mux := newTestStreamMux(rooms, &memParticipantRepo{}, &fakeIngressManager{})

	rec := postJSON(t, mux, "/api/v1/rooms/room-1/stream/start", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusGone {
		t.Fatalf("closed room: want status %d, got %d (body: %s)", http.StatusGone, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_UNAVAILABLE" {
		t.Fatalf("closed room: want error code ROOM_UNAVAILABLE, got %q", code)
	}
	if rooms.rooms["room-1"].ActiveStreamSessionID != nil {
		t.Fatal("closed room must not claim the stream slot")
	}
}

// TestStartStreamHandlerExpiredRoomReturns410 pins the expiry gate at the
// wire level: an expired-but-open room (the cleanup reap has not caught up
// yet) answers 410 ROOM_EXPIRED instead of creating a fresh WHIP ingress.
func TestStartStreamHandlerExpiredRoomReturns410(t *testing.T) {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {RoomID: "room-1", Status: "open", OwnerSessionID: "owner-1", ExpiresAt: time.Now().UTC().Add(-time.Hour)},
	}}
	mux := newTestStreamMux(rooms, &memParticipantRepo{}, &fakeIngressManager{})

	rec := postJSON(t, mux, "/api/v1/rooms/room-1/stream/start", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusGone {
		t.Fatalf("expired room: want status %d, got %d (body: %s)", http.StatusGone, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_EXPIRED" {
		t.Fatalf("expired room: want error code ROOM_EXPIRED, got %q", code)
	}
	if rooms.rooms["room-1"].ActiveStreamSessionID != nil {
		t.Fatal("expired room must not claim the stream slot")
	}
}

// TestStartStreamHandlerBroadcasterGoneReturns409 pins the claim→insert window
// fix at the wire level: when the broadcaster's session has left between the
// slot claim and the stream-row insert, StartStream tears the stream down and
// the handler answers 409 BROADCASTER_GONE.
func TestStartStreamHandlerBroadcasterGoneReturns409(t *testing.T) {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {RoomID: "room-1", Status: "open", OwnerSessionID: "owner-1", ExpiresAt: time.Now().UTC().Add(time.Hour)},
	}}
	leftAt := time.Now().UTC()
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: "room-1", Role: "owner", LeftAt: &leftAt},
	}}
	ingress := &fakeIngressManager{}
	mux := newTestStreamMux(rooms, participants, ingress)

	rec := postJSON(t, mux, "/api/v1/rooms/room-1/stream/start", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("broadcaster gone: want status %d, got %d (body: %s)", http.StatusConflict, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "BROADCASTER_GONE" {
		t.Fatalf("broadcaster gone: want error code BROADCASTER_GONE, got %q", code)
	}
	if rooms.rooms["room-1"].ActiveStreamSessionID != nil {
		t.Fatal("slot must be released when the broadcaster left during start")
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-1" {
		t.Fatalf("ingress must be deleted when the broadcaster left during start, got %v", ingress.deleted)
	}
}

func TestStartStreamHandlerClaimsSlotAndReturnsWhipInfo(t *testing.T) {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {RoomID: "room-1", Status: "open", OwnerSessionID: "owner-1", ExpiresAt: time.Now().UTC().Add(time.Hour)},
	}}
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: "room-1", Role: "owner"},
	}}
	mux := newTestStreamMux(rooms, participants, &fakeIngressManager{})

	rec := postJSON(t, mux, "/api/v1/rooms/room-1/stream/start", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("start stream: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	var got service.StartStreamResult
	decodeBody(t, rec, &got)
	if got.StreamSessionID == "" || got.WhipURL != "https://whip.test/room-1" ||
		got.WhipBearerToken != "stream-key" || got.IngressID != "ing-1" ||
		got.IngressParticipantIdentity != "stream:room-1" {
		t.Fatalf("unexpected start response: %+v", got)
	}
	room := rooms.rooms["room-1"]
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != got.StreamSessionID {
		t.Fatalf("slot must hold the new stream id, got %v", room.ActiveStreamSessionID)
	}
}

func (*fakeIngressManager) RetireRoomIngress(ctx context.Context, room string) error {
	return ctx.Err()
}
