package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/config"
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

func (m *memRoomRepo) ClaimActiveStream(ctx context.Context, roomID, streamSessionID, actor string, version int64) error {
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

func (m *memRoomRepo) ListClosedNotExpired(ctx context.Context) ([]string, error) { return nil, nil }

func (m *memRoomRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

type memParticipantRepo struct {
	byID      map[string]*domain.ParticipantSession
	leftCalls []string
	kickCalls []string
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

func (m *memParticipantRepo) SetLeftAt(ctx context.Context, id string) error {
	m.leftCalls = append(m.leftCalls, id)
	if p, ok := m.byID[id]; ok {
		left := time.Now().UTC()
		p.LeftAt = &left
	}
	return nil
}

func (m *memParticipantRepo) Kick(ctx context.Context, id string) error {
	m.kickCalls = append(m.kickCalls, id)
	p, ok := m.byID[id]
	if !ok {
		return domain.ErrParticipantNotFound
	}
	left := time.Now().UTC()
	p.LeftAt = &left
	p.Kicked = true
	return nil
}

func (m *memParticipantRepo) ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error {
	p, ok := m.byID[id]
	if !ok {
		return domain.ErrParticipantNotFound
	}
	if p.Kicked {
		return domain.ErrParticipantKicked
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
	var active []domain.ParticipantSession
	for _, p := range m.byID {
		if p.RoomID == roomID && p.LeftAt == nil {
			active = append(active, *p)
		}
	}
	return active, nil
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

func (fakeTokenIssuer) GenerateToken(roomID, participantID, displayName string, muted bool) (string, error) {
	return "livekit-token", nil
}

func (fakeTokenIssuer) GetURL() string { return "ws://livekit.test" }

// stubLKService is a service.LiveKitRoomService fake: it records the
// participants CloseRoom asks LiveKit to disconnect.
type stubLKService struct {
	removeCalls []string
}

func (s *stubLKService) MuteParticipantTrack(ctx context.Context, roomName, identity string, muted bool) error {
	return nil
}

func (s *stubLKService) UpdateParticipantMetadata(ctx context.Context, roomName, identity string, metadata string) error {
	return nil
}

func (s *stubLKService) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	s.removeCalls = append(s.removeCalls, identity)
	return nil
}

const (
	testAdminToken = "test-admin-token"
	testInviteKey  = "test-invite-secret-0123456789"
)

var testAdminKeys, _ = config.SingleAdminKey(testAdminToken)

func newTestRoomHandler() *RoomHandler {
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{}}
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
	streams := &memStreamRepo{}
	svc := service.NewRoomService(
		rooms,
		participants,
		streams,
		service.NewInviteService(testInviteKey),
		&stubLKService{},
		service.NewStreamService(rooms, participants, streams, nil, ""),
		time.Hour,
		16,
	)
	return NewRoomHandler(svc, fakeTokenIssuer{}, testAdminKeys)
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
		service.NewStreamService(rooms, participants, streams, nil, ""),
		time.Hour,
		16,
	)
	mux := newTestMux(NewRoomHandler(svc, fakeTokenIssuer{}, testAdminKeys))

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

// closeRoomFixture builds a handler over a single owned room with an owner
// and one active member, plus a stub LiveKit service recording disconnects.
func closeRoomFixture(t *testing.T) (*http.ServeMux, *memRoomRepo, *memParticipantRepo, *stubLKService, string) {
	t.Helper()
	room := &domain.Room{
		RoomID:         "room-close",
		Status:         "open",
		OwnerSessionID: "owner-1",
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      time.Now().UTC().Add(time.Hour),
	}
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1":  {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
		"member-1": {ParticipantSessionID: "member-1", RoomID: room.RoomID, DisplayName: "Bob", Role: "member"},
	}}
	streams := &memStreamRepo{}
	lk := &stubLKService{}
	svc := service.NewRoomService(
		rooms,
		participants,
		streams,
		service.NewInviteService(testInviteKey),
		lk,
		service.NewStreamService(rooms, participants, streams, nil, ""),
		time.Hour,
		16,
	)
	return newTestMux(NewRoomHandler(svc, fakeTokenIssuer{}, testAdminKeys)), rooms, participants, lk, room.RoomID
}

// TestCloseRoomRequiresOwner guards the ownership gate: a non-owner session
// is answered 403 NOT_OWNER and the room stays untouched.
func TestCloseRoomRequiresOwner(t *testing.T) {
	mux, rooms, participants, lk, roomID := closeRoomFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "member-1",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("close by non-owner: want status %d, got %d (body: %s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "NOT_OWNER" {
		t.Fatalf("close by non-owner: want code NOT_OWNER, got %q", code)
	}
	if rooms.rooms[roomID].Status != "open" {
		t.Fatalf("a rejected close must leave the room open, got %q", rooms.rooms[roomID].Status)
	}
	if len(lk.removeCalls) != 0 || len(participants.leftCalls) != 0 {
		t.Fatal("a rejected close must not disconnect anyone")
	}
}

// TestCloseRoomUnknownRoomReturns404 pins the room-not-found mapping.
func TestCloseRoomUnknownRoomReturns404(t *testing.T) {
	mux, _, _, _, _ := closeRoomFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/room-missing/close", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("close unknown room: want status %d, got %d (body: %s)", http.StatusNotFound, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_NOT_FOUND" {
		t.Fatalf("close unknown room: want code ROOM_NOT_FOUND, got %q", code)
	}
}

// TestCloseRoomRequiresSessionID pins the request validation: a missing
// participant_session_id is 400 MISSING_SESSION_ID.
func TestCloseRoomRequiresSessionID(t *testing.T) {
	mux, rooms, _, _, roomID := closeRoomFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("close without session id: want status %d, got %d (body: %s)", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "MISSING_SESSION_ID" {
		t.Fatalf("close without session id: want code MISSING_SESSION_ID, got %q", code)
	}
	if rooms.rooms[roomID].Status != "open" {
		t.Fatal("a validation failure must not close the room")
	}
}

// TestCloseRoomByOwnerClosesRoomAndDisconnectsParticipants pins the success
// contract: 200 with {"closed":true}, the room status flips to closed, and
// every active participant (owner included) is disconnected and marked left.
func TestCloseRoomByOwnerClosesRoomAndDisconnectsParticipants(t *testing.T) {
	mux, rooms, participants, lk, roomID := closeRoomFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("close by owner: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	var body closeRoomResponse
	decodeBody(t, rec, &body)
	if !body.Closed {
		t.Fatalf("close by owner: want closed=true, got %v", body.Closed)
	}
	if rooms.rooms[roomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[roomID].Status)
	}
	if len(lk.removeCalls) != 2 {
		t.Fatalf("expected LiveKit removal for both active participants, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 2 {
		t.Fatalf("expected left_at for both active participants, got %v", participants.leftCalls)
	}
	for _, id := range []string{"owner-1", "member-1"} {
		if participants.byID[id].LeftAt == nil {
			t.Fatalf("participant %s must be marked left", id)
		}
	}
}

// TestCloseRoomIsIdempotent pins the idempotency contract: a second close of
// an already-closed room answers 200 without repeating any effect.
func TestCloseRoomIsIdempotent(t *testing.T) {
	mux, rooms, participants, lk, roomID := closeRoomFixture(t)

	first := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "owner-1",
	})
	if first.Code != http.StatusOK {
		t.Fatalf("first close: want status %d, got %d (body: %s)", http.StatusOK, first.Code, first.Body.String())
	}

	second := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "owner-1",
	})
	if second.Code != http.StatusOK {
		t.Fatalf("second close: want status %d, got %d (body: %s)", http.StatusOK, second.Code, second.Body.String())
	}
	var body closeRoomResponse
	decodeBody(t, second, &body)
	if !body.Closed {
		t.Fatalf("second close: want closed=true, got %v", body.Closed)
	}

	// No repeated effects: exactly one status flip and one disconnect pass.
	if rooms.rooms[roomID].Status != "closed" {
		t.Fatalf("room status = %q, want closed", rooms.rooms[roomID].Status)
	}
	if len(lk.removeCalls) != 2 {
		t.Fatalf("idempotent close must not disconnect again, got %v", lk.removeCalls)
	}
	if len(participants.leftCalls) != 2 {
		t.Fatalf("idempotent close must not set left_at again, got %v", participants.leftCalls)
	}
}

// TestJoinAndRejoinAfterCloseReturn410 pins the post-close behavior: a closed
// room rejects both join (by invite token) and rejoin (of a participant
// session) with 410 ROOM_UNAVAILABLE / ROOM_EXPIRED.
func TestJoinAndRejoinAfterCloseReturn410(t *testing.T) {
	mux, _, _, _, roomID := closeRoomFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/close", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("close: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	// Join by invite token: the token is still cryptographically valid, the
	// room state check must reject it.
	token := service.NewInviteService(testInviteKey).GenerateToken(roomID, time.Now().UTC().Add(time.Hour))
	rec = postJSON(t, mux, "/api/v1/rooms/join", map[string]string{
		"invite_token": token,
		"display_name": "Latecomer",
	})
	if rec.Code != http.StatusGone {
		t.Fatalf("join closed room: want status %d, got %d (body: %s)", http.StatusGone, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_UNAVAILABLE" {
		t.Fatalf("join closed room: want code ROOM_UNAVAILABLE, got %q", code)
	}

	// Rejoin of a closed room's participant.
	rec = postJSON(t, mux, "/api/v1/rooms/rejoin", map[string]string{
		"participant_session_id": "member-1",
	})
	if rec.Code != http.StatusGone {
		t.Fatalf("rejoin closed room: want status %d, got %d (body: %s)", http.StatusGone, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_UNAVAILABLE" {
		t.Fatalf("rejoin closed room: want code ROOM_UNAVAILABLE, got %q", code)
	}
}

// kickFixture builds a handler over a single owned room with an owner, one
// active member, and a member of another room, plus a stub LiveKit service.
func kickFixture(t *testing.T) (*http.ServeMux, *memRoomRepo, *memParticipantRepo, *stubLKService, string) {
	t.Helper()
	room := &domain.Room{
		RoomID:         "room-kick",
		Status:         "open",
		OwnerSessionID: "owner-1",
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      time.Now().UTC().Add(time.Hour),
	}
	rooms := &memRoomRepo{rooms: map[string]*domain.Room{room.RoomID: room}}
	participants := &memParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1":  {ParticipantSessionID: "owner-1", RoomID: room.RoomID, DisplayName: "Alice", Role: "owner"},
		"member-1": {ParticipantSessionID: "member-1", RoomID: room.RoomID, DisplayName: "Bob", Role: "member"},
		"other-1":  {ParticipantSessionID: "other-1", RoomID: "room-other", DisplayName: "Eve", Role: "member"},
	}}
	streams := &memStreamRepo{}
	lk := &stubLKService{}
	svc := service.NewRoomService(
		rooms,
		participants,
		streams,
		service.NewInviteService(testInviteKey),
		lk,
		service.NewStreamService(rooms, participants, streams, nil, ""),
		time.Hour,
		16,
	)
	return newTestMux(NewRoomHandler(svc, fakeTokenIssuer{}, testAdminKeys)), rooms, participants, lk, room.RoomID
}

// TestKickRequiresOwner guards the ownership gate: a non-owner session gets
// 403 NOT_OWNER and nobody is disconnected.
func TestKickRequiresOwner(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/owner-1/kick", map[string]string{
		"participant_session_id": "member-1",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("kick by non-owner: want status %d, got %d (body: %s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "NOT_OWNER" {
		t.Fatalf("kick by non-owner: want code NOT_OWNER, got %q", code)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a rejected kick must not disconnect anyone")
	}
}

// TestKickSelfReturns500 pins the self-kick rejection: a plain error mapped to
// 500 KICK_FAILED.
func TestKickSelfReturns500(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/owner-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("self-kick: want status %d, got %d (body: %s)", http.StatusInternalServerError, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "KICK_FAILED" {
		t.Fatalf("self-kick: want code KICK_FAILED, got %q", code)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a self-kick must not disconnect anyone")
	}
}

// TestKickTargetInOtherRoomReturns500 pins the cross-room rejection: a plain
// error mapped to 500 KICK_FAILED.
func TestKickTargetInOtherRoomReturns500(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/other-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("cross-room kick: want status %d, got %d (body: %s)", http.StatusInternalServerError, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "KICK_FAILED" {
		t.Fatalf("cross-room kick: want code KICK_FAILED, got %q", code)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a cross-room kick must not disconnect anyone")
	}
}

// TestKickByOwnerRemovesAndMarksKicked pins the success contract: 200 with
// {"kicked":true}, RemoveParticipant called for the target, and the target row
// marked kicked with left_at set.
func TestKickByOwnerRemovesAndMarksKicked(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("kick by owner: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	var body kickResponse
	decodeBody(t, rec, &body)
	if !body.Kicked {
		t.Fatalf("kick by owner: want kicked=true, got %v", body.Kicked)
	}
	if len(lk.removeCalls) != 1 || lk.removeCalls[0] != "member-1" {
		t.Fatalf("expected one LiveKit removal for member-1, got %v", lk.removeCalls)
	}
	target := participants.byID["member-1"]
	if !target.Kicked {
		t.Fatal("the target must be marked kicked")
	}
	if target.LeftAt == nil {
		t.Fatal("the target must be marked left")
	}
}

// TestKickIsIdempotent pins the idempotency contract: a repeated kick answers
// 200 without repeating any effect.
func TestKickIsIdempotent(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	first := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if first.Code != http.StatusOK {
		t.Fatalf("first kick: want status %d, got %d (body: %s)", http.StatusOK, first.Code, first.Body.String())
	}
	second := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if second.Code != http.StatusOK {
		t.Fatalf("second kick: want status %d, got %d (body: %s)", http.StatusOK, second.Code, second.Body.String())
	}
	if len(lk.removeCalls) != 1 || len(participants.kickCalls) != 1 {
		t.Fatalf("a repeated kick must not repeat effects, got removes=%v kicks=%v", lk.removeCalls, participants.kickCalls)
	}
}

// TestKickUnknownRoomReturns404 pins the room-not-found mapping.
func TestKickUnknownRoomReturns404(t *testing.T) {
	mux, _, _, _, _ := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/room-missing/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("kick unknown room: want status %d, got %d (body: %s)", http.StatusNotFound, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "ROOM_NOT_FOUND" {
		t.Fatalf("kick unknown room: want code ROOM_NOT_FOUND, got %q", code)
	}
}

// TestKickUnknownTargetReturns404 pins the participant-not-found mapping.
func TestKickUnknownTargetReturns404(t *testing.T) {
	mux, _, _, _, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/ghost/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("kick unknown target: want status %d, got %d (body: %s)", http.StatusNotFound, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "PARTICIPANT_NOT_FOUND" {
		t.Fatalf("kick unknown target: want code PARTICIPANT_NOT_FOUND, got %q", code)
	}
}

// TestKickRequiresRequesterID pins the request validation: a missing requester
// participant_session_id is 400 MISSING_REQUESTER_ID.
func TestKickRequiresRequesterID(t *testing.T) {
	mux, _, participants, lk, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("kick without requester: want status %d, got %d (body: %s)", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "MISSING_REQUESTER_ID" {
		t.Fatalf("kick without requester: want code MISSING_REQUESTER_ID, got %q", code)
	}
	if len(lk.removeCalls) != 0 || len(participants.kickCalls) != 0 {
		t.Fatal("a validation failure must not disconnect anyone")
	}
}

// TestRejoinKickedReturns403 pins the kicked-rejoin rejection: after a kick,
// the kicked session is rejected with 403 PARTICIPANT_KICKED.
func TestRejoinKickedReturns403(t *testing.T) {
	mux, _, _, _, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("kick: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	rec = postJSON(t, mux, "/api/v1/rooms/rejoin", map[string]string{
		"participant_session_id": "member-1",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rejoin kicked: want status %d, got %d (body: %s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
	if code := roomErrorCode(rec); code != "PARTICIPANT_KICKED" {
		t.Fatalf("rejoin kicked: want code PARTICIPANT_KICKED, got %q", code)
	}
}

// TestJoinAfterKickCreatesNewSession pins the re-entry rule: the only way back
// for a kicked participant is a fresh join with the invite token, which creates
// a new participant session.
func TestJoinAfterKickCreatesNewSession(t *testing.T) {
	mux, _, participants, _, roomID := kickFixture(t)

	rec := postJSON(t, mux, "/api/v1/rooms/"+roomID+"/participants/member-1/kick", map[string]string{
		"participant_session_id": "owner-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("kick: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	token := service.NewInviteService(testInviteKey).GenerateToken(roomID, time.Now().UTC().Add(time.Hour))
	rec = postJSON(t, mux, "/api/v1/rooms/join", map[string]string{
		"invite_token": token,
		"display_name": "Bob",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("fresh join after kick: want status %d, got %d (body: %s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	var body joinRoomResponse
	decodeBody(t, rec, &body)
	if body.ParticipantSessionID == "member-1" {
		t.Fatal("a fresh join must create a new participant session, not reuse the kicked one")
	}
	if _, ok := participants.byID[body.ParticipantSessionID]; !ok {
		t.Fatal("the new session must be persisted")
	}
}

func TestRoomDetailsAndPreview(t *testing.T) {
	mux := newTestMux(newTestRoomHandler())
	const base = "/api/v1/rooms"
	create := func(name, mode string) *httptest.ResponseRecorder {
		return postJSON(t, mux, base, map[string]string{"admin_token": testAdminToken, "owner_display_name": "owner", "name": name, "mode": mode})
	}
	nullMode := postJSON(t, mux, base, map[string]any{"admin_token": testAdminToken, "owner_display_name": "owner", "mode": nil})
	if roomErrorCode(nullMode) != "INVALID_ROOM_MODE" {
		t.Fatal("explicit null must not be treated as an omitted mode")
	}
	name := strings.Repeat("Ю", 80)
	for _, tc := range []struct{ name, mode, code string }{{name + "ю", "stream", "INVALID_ROOM_NAME"}, {"", "other", "INVALID_ROOM_MODE"}, {"", "", "INVALID_ROOM_MODE"}} {
		rec := create(tc.name, tc.mode)
		if rec.Code != 400 || roomErrorCode(rec) != tc.code {
			t.Fatal("invalid room details accepted")
		}
	}
	rec := create(" "+name+" ", "cinema")
	var created createRoomResponse
	decodeBody(t, rec, &created)
	if rec.Code != 201 || created.Name != name || created.Mode != "cinema" || created.ExpiresAt == "" {
		t.Fatal("room details missing")
	}
	preview := func(token string) *httptest.ResponseRecorder {
		return postJSON(t, mux, base+"/preview", map[string]string{"invite_token": token})
	}
	for range 2 {
		rec = preview(created.InviteToken)
		var summary map[string]any
		decodeBody(t, rec, &summary)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || len(summary) != 5 || summary["name"] != name || summary["mode"] != "cinema" || summary["active_stream"] != false || summary["capacity"] == nil || summary["participant_count"] != float64(0) {
			t.Fatal("unexpected preview contract")
		}
	}
	rec = preview(created.InviteToken + "x")
	if rec.Code != 401 || roomErrorCode(rec) != "INVALID_TOKEN" || strings.Contains(rec.Body.String(), name) {
		t.Fatal("invalid preview")
	}
	rec = postJSON(t, mux, base+"/join", map[string]string{"invite_token": created.InviteToken, "display_name": "guest"})
	var joined joinRoomResponse
	decodeBody(t, rec, &joined)
	if rec.Code != 200 || joined.Name != name || joined.Mode != "cinema" || joined.ExpiresAt != created.ExpiresAt {
		t.Fatal("join differs from create")
	}
	rec = postJSON(t, mux, base+"/rejoin", map[string]string{"participant_session_id": joined.ParticipantSessionID})
	var restored rejoinRoomResponse
	decodeBody(t, rec, &restored)
	if rec.Code != 200 || restored.Name != name || restored.Mode != "cinema" || restored.ExpiresAt != created.ExpiresAt {
		t.Fatal("rejoin differs from create")
	}
	rec = postJSON(t, mux, base+"/"+created.RoomID+"/close", map[string]string{"participant_session_id": created.OwnerSessionID})
	if rec.Code != 200 {
		t.Fatal("close failed")
	}
	rec = preview(created.InviteToken)
	if rec.Code != 410 || strings.Contains(rec.Body.String(), name) {
		t.Fatal("closed room preview")
	}
}

func (r *memParticipantRepo) GetByPublicID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	return r.GetByID(ctx, id)
}

func (*memRoomRepo) UpdateBroadcast(context.Context, string, repository.BroadcastUpdate) error {
	panic("unexpected broadcast update")
}
