package handlers

import (
	"context"
	"net/http"
	"testing"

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

func newTestStreamMux(rooms *memRoomRepo, ingress *fakeIngressManager) *http.ServeMux {
	svc := service.NewStreamService(rooms, &memStreamRepo{}, ingress, "")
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
			ActiveStreamSessionID: &existing,
		},
	}}
	mux := newTestStreamMux(rooms, &fakeIngressManager{})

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

func TestStartStreamHandlerClaimsSlotAndReturnsWhipInfo(t *testing.T) {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{
		"room-1": {RoomID: "room-1", Status: "open", OwnerSessionID: "owner-1"},
	}}
	mux := newTestStreamMux(rooms, &fakeIngressManager{})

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
