package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

// --- in-memory repositories (fakes for handler-level tests) ---

type memRoomRepo struct {
	rooms map[string]*domain.Room
}

func (m *memRoomRepo) Create(ctx context.Context, room *domain.Room) error {
	m.rooms[room.RoomID] = room
	return nil
}

func (m *memRoomRepo) GetByID(ctx context.Context, roomID string) (*domain.Room, error) {
	r, ok := m.rooms[roomID]
	if !ok {
		return nil, domain.ErrRoomNotFound
	}
	return r, nil
}

func (m *memRoomRepo) ClaimActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	r, ok := m.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	if r.ActiveStreamSessionID != nil {
		return domain.ErrStreamSlotOccupied
	}
	id := streamSessionID
	r.ActiveStreamSessionID = &id
	return nil
}

func (m *memRoomRepo) ClearActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	r, ok := m.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	if r.ActiveStreamSessionID != nil && *r.ActiveStreamSessionID == streamSessionID {
		r.ActiveStreamSessionID = nil
	}
	return nil
}

func (m *memRoomRepo) SetStatus(ctx context.Context, roomID string, status string) error {
	r, ok := m.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	r.Status = status
	return nil
}

func (m *memRoomRepo) CountActiveParticipants(ctx context.Context, roomID string) (int, error) {
	return 0, nil
}

func (m *memRoomRepo) DeleteExpired(ctx context.Context) (int64, error) { return 0, nil }

func (m *memRoomRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

type memParticipantRepo struct {
	byID map[string]*domain.ParticipantSession
}

func (m *memParticipantRepo) Create(ctx context.Context, p *domain.ParticipantSession) error {
	m.byID[p.ParticipantSessionID] = p
	return nil
}

func (m *memParticipantRepo) CreateIfCapacity(ctx context.Context, p *domain.ParticipantSession, maxActive int) error {
	active := 0
	for _, existing := range m.byID {
		if existing.RoomID == p.RoomID && existing.LeftAt == nil {
			active++
		}
	}
	if active >= maxActive {
		return domain.ErrRoomFull
	}
	return m.Create(ctx, p)
}

func (m *memParticipantRepo) GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	p, ok := m.byID[id]
	if !ok {
		return nil, domain.ErrParticipantNotFound
	}
	return p, nil
}

func (m *memParticipantRepo) SetLeftAt(ctx context.Context, id string) error { return nil }

func (m *memParticipantRepo) ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error {
	p, ok := m.byID[id]
	if !ok {
		return domain.ErrParticipantNotFound
	}
	if p.LeftAt == nil {
		return nil
	}
	active := 0
	for _, existing := range m.byID {
		if existing.RoomID == p.RoomID && existing.LeftAt == nil {
			active++
		}
	}
	if active >= maxActive {
		return domain.ErrRoomFull
	}
	p.LeftAt = nil
	return nil
}

func (m *memParticipantRepo) SetMutedByOwner(ctx context.Context, participantSessionID string, muted bool) error {
	return nil
}

func (m *memParticipantRepo) ListActiveByRoom(ctx context.Context, roomID string) ([]domain.ParticipantSession, error) {
	return nil, nil
}

func (m *memParticipantRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

type memStreamRepo struct{}

func (m *memStreamRepo) Create(ctx context.Context, s *domain.StreamSession) error { return nil }

func (m *memStreamRepo) GetByID(ctx context.Context, id string) (*domain.StreamSession, error) {
	return nil, domain.ErrStreamNotActive
}

func (m *memStreamRepo) GetByIngressID(ctx context.Context, ingressID string) (*domain.StreamSession, error) {
	return nil, domain.ErrStreamNotActive
}

func (m *memStreamRepo) GetActiveByRoom(ctx context.Context, roomID string) (*domain.StreamSession, error) {
	return nil, domain.ErrStreamNotActive
}

func (m *memStreamRepo) SetState(ctx context.Context, id string, state string) error { return nil }

func (m *memStreamRepo) End(ctx context.Context, id string) error { return nil }

func (m *memStreamRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

type fakeTokenIssuer struct{}

func (fakeTokenIssuer) GenerateToken(roomID, participantID, displayName string) (string, error) {
	return "livekit-token", nil
}

func (fakeTokenIssuer) GetURL() string { return "ws://livekit.test" }

const (
	testAdminToken = "test-admin-token"
	testInviteKey  = "test-invite-secret-0123456789"
)

func newTestRoomHandler() *RoomHandler {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{}}
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
	streams := &memStreamRepo{}
	svc := service.NewRoomService(
		rooms,
		participants,
		streams,
		service.NewInviteService(testInviteKey),
		nil,
		service.NewStreamService(rooms, streams, nil, ""),
		time.Hour,
		16,
	)
	return NewRoomHandler(svc, fakeTokenIssuer{}, testAdminToken)
}

func newTestMux(h *RoomHandler) *http.ServeMux {
	mux := http.NewServeMux()
	h.Register(mux)
	return mux
}

func postJSON(t *testing.T, mux *http.ServeMux, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// roomErrorCode extracts the error code from a JSON error envelope, returning
// "" for non-error (success) bodies.
func roomErrorCode(rec *httptest.ResponseRecorder) string {
	var env api.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		return ""
	}
	return env.Error.Code
}

// decodeBody decodes a JSON success response body.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
}

// TestCreateRoomDisplayNameLengthCountsRunes guards that owner_display_name
// length is measured in UTF-8 runes, not bytes: 50 Cyrillic characters are
// 100 bytes and must pass validation, 51 runes must be rejected.
func TestCreateRoomDisplayNameLengthCountsRunes(t *testing.T) {
	mux := newTestMux(newTestRoomHandler())

	name50 := strings.Repeat("я", 50)
	if len(name50) != 100 {
		t.Fatalf("precondition: 50 Cyrillic runes must be 100 bytes, got %d", len(name50))
	}

	rec := postJSON(t, mux, "/api/v1/rooms", map[string]string{
		"owner_display_name": name50,
		"admin_token":        testAdminToken,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("50-rune display name: want status %d, got %d (body: %s)",
			http.StatusCreated, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code == "INVALID_DISPLAY_NAME" {
		t.Fatalf("50-rune display name must pass validation, got INVALID_DISPLAY_NAME")
	}

	rec = postJSON(t, mux, "/api/v1/rooms", map[string]string{
		"owner_display_name": strings.Repeat("я", 51),
		"admin_token":        testAdminToken,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("51-rune display name: want status %d, got %d (body: %s)",
			http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "INVALID_DISPLAY_NAME" {
		t.Fatalf("51-rune display name: want code INVALID_DISPLAY_NAME, got %q", code)
	}
}

// TestJoinRoomDisplayNameLengthCountsRunes guards the same rune-based limit on
// the join endpoint: 50 Cyrillic characters pass validation, 51 runes are
// rejected with 400 INVALID_DISPLAY_NAME.
func TestJoinRoomDisplayNameLengthCountsRunes(t *testing.T) {
	h := newTestRoomHandler()
	mux := newTestMux(h)

	rec := postJSON(t, mux, "/api/v1/rooms", map[string]string{
		"owner_display_name": "owner",
		"admin_token":        testAdminToken,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create room: want status %d, got %d (body: %s)",
			http.StatusCreated, rec.Code, rec.Body.String())
	}
	var created createRoomResponse
	decodeBody(t, rec, &created)

	rec = postJSON(t, mux, "/api/v1/rooms/join", map[string]string{
		"invite_token": created.InviteToken,
		"display_name": strings.Repeat("щ", 50),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("join with 50-rune display name: want status %d, got %d (body: %s)",
			http.StatusOK, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code == "INVALID_DISPLAY_NAME" {
		t.Fatalf("50-rune display name must pass validation, got INVALID_DISPLAY_NAME")
	}

	rec = postJSON(t, mux, "/api/v1/rooms/join", map[string]string{
		"invite_token": created.InviteToken,
		"display_name": strings.Repeat("щ", 51),
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("join with 51-rune display name: want status %d, got %d (body: %s)",
			http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "INVALID_DISPLAY_NAME" {
		t.Fatalf("join with 51-rune display name: want code INVALID_DISPLAY_NAME, got %q", code)
	}
}

// TestDisplayNameEmptyRejected guards that an empty display name still fails
// validation on both create and join.
func TestDisplayNameEmptyRejected(t *testing.T) {
	mux := newTestMux(newTestRoomHandler())

	rec := postJSON(t, mux, "/api/v1/rooms", map[string]string{
		"owner_display_name": "",
		"admin_token":        testAdminToken,
	})
	if rec.Code != http.StatusBadRequest || roomErrorCode(rec) != "INVALID_DISPLAY_NAME" {
		t.Fatalf("create with empty owner_display_name: want 400 INVALID_DISPLAY_NAME, got %d %q",
			rec.Code, roomErrorCode(rec))
	}

	rec = postJSON(t, mux, "/api/v1/rooms/join", map[string]string{
		"invite_token": "any",
		"display_name": "",
	})
	if rec.Code != http.StatusBadRequest || roomErrorCode(rec) != "INVALID_DISPLAY_NAME" {
		t.Fatalf("join with empty display_name: want 400 INVALID_DISPLAY_NAME, got %d %q",
			rec.Code, roomErrorCode(rec))
	}
}

// TestRejoinRoomFullRoomReturns409 guards that a capacity-rejected rejoin is
// mapped to 409 ROOM_FULL, matching the join endpoint.
func TestRejoinRoomFullRoomReturns409(t *testing.T) {
	room := &domain.Room{
		RoomID:         "room-1",
		Status:         "open",
		OwnerSessionID: "owner-1",
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      time.Now().UTC().Add(time.Hour),
	}
	leftAt := time.Now().UTC()
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p-left": {
			ParticipantSessionID: "p-left",
			RoomID:               "room-1",
			DisplayName:          "Left",
			Role:                 "member",
			JoinedAt:             time.Now().UTC().Add(-time.Hour),
			LeftAt:               &leftAt,
		},
	}}
	for i := 0; i < 16; i++ {
		id := "p-" + string(rune('a'+i))
		participants.byID[id] = &domain.ParticipantSession{
			ParticipantSessionID: id,
			RoomID:               "room-1",
			DisplayName:          "Member",
			Role:                 "member",
			JoinedAt:             time.Now().UTC(),
		}
	}
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{"room-1": room}}
	streams := &memStreamRepo{}
	svc := service.NewRoomService(
		rooms,
		participants,
		streams,
		service.NewInviteService(testInviteKey),
		nil,
		service.NewStreamService(rooms, streams, nil, ""),
		time.Hour,
		16,
	)
	mux := newTestMux(NewRoomHandler(svc, fakeTokenIssuer{}, testAdminToken))

	rec := postJSON(t, mux, "/api/v1/rooms/rejoin", map[string]string{
		"participant_session_id": "p-left",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("rejoin at cap: want status %d, got %d (body: %s)", http.StatusConflict, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_FULL" {
		t.Fatalf("rejoin at cap: want code ROOM_FULL, got %q", code)
	}
}

// TestCreateRoomRejectsOversizedBody guards the 64 KiB request-body cap in
// api.DecodeJSON: a 1 MiB JSON body is rejected with 413 PAYLOAD_TOO_LARGE
// before any validation or service call runs.
func TestCreateRoomRejectsOversizedBody(t *testing.T) {
	mux := newTestMux(newTestRoomHandler())

	rec := postJSON(t, mux, "/api/v1/rooms", map[string]string{
		"owner_display_name": strings.Repeat("a", 1<<20),
		"admin_token":        testAdminToken,
	})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: want status %d, got %d (body: %s)",
			http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("oversized body: want code PAYLOAD_TOO_LARGE, got %q", code)
	}
}
