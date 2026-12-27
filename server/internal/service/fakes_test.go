package service

import (
	"context"
	"sync"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

// stubRoomRepo is an in-memory RoomRepository used by the service-layer tests.
// A mutex guards the room state so ClaimActiveStream is atomic under concurrent
// StartStream calls.
type stubRoomRepo struct {
	mu            sync.Mutex
	rooms         map[string]*domain.Room
	activeCount   int
	created       []*domain.Room
	events        *[]string
	closedRoomIDs []string
	claimErr      error
	clearErr      error
	onClaim       func()
	// claimStreams mirrors the SQLite repository, where the conditional slot
	// claim and the `provisioning` row commit in one transaction. When set,
	// ClaimActiveStream records that row before returning a successful claim.
	claimStreams *stubStreamRepo
}

func (s *stubRoomRepo) Create(ctx context.Context, room *domain.Room) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rooms == nil {
		s.rooms = map[string]*domain.Room{}
	}
	s.rooms[room.RoomID] = room
	s.created = append(s.created, room)
	return nil
}

func (s *stubRoomRepo) GetByID(ctx context.Context, roomID string) (*domain.Room, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[roomID]
	if !ok {
		return nil, domain.ErrRoomNotFound
	}
	// Return a copy so concurrent readers never observe a field mid-write.
	cp := *r
	return &cp, nil
}

func (s *stubRoomRepo) ClaimActiveStream(ctx context.Context, roomID, streamSessionID, actor string, version int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	if s.onClaim != nil {
		s.onClaim()
	}
	if s.claimErr != nil {
		return s.claimErr
	}
	if r.ActiveStreamSessionID != nil {
		return domain.ErrStreamSlotOccupied
	}
	id := streamSessionID
	r.ActiveStreamSessionID = &id
	if s.claimStreams != nil {
		// Mirror the SQLite repository: the claim and its `provisioning` row
		// commit together, so a failed insert rolls the slot claim back.
		if err := s.claimStreams.Create(ctx, &domain.StreamSession{
			StreamSessionID:      streamSessionID,
			RoomID:               roomID,
			ParticipantSessionID: actor,
			State:                "provisioning",
			StartedAt:            time.Now().UTC(),
		}); err != nil {
			r.ActiveStreamSessionID = nil
			return err
		}
	}
	return nil
}

func (s *stubRoomRepo) ClearActiveStream(ctx context.Context, roomID, streamSessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events != nil {
		*s.events = append(*s.events, "clear_active_stream")
	}
	if s.clearErr != nil {
		return s.clearErr
	}
	r, ok := s.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	if r.ActiveStreamSessionID != nil && *r.ActiveStreamSessionID == streamSessionID {
		r.ActiveStreamSessionID = nil
	}
	return nil
}

func (s *stubRoomRepo) SetStatus(ctx context.Context, roomID string, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	r.Status = status
	return nil
}

func (s *stubRoomRepo) CountActiveParticipants(ctx context.Context, roomID string) (int, error) {
	return s.activeCount, nil
}

func (s *stubRoomRepo) DeleteExpired(ctx context.Context) (int64, error) { return 0, nil }

// ListClosedNotExpired reports the ids seeded by the test; reconcile tests
// seed closedRoomIDs directly instead of flipping stored room statuses.
func (s *stubRoomRepo) ListClosedNotExpired(ctx context.Context) ([]string, error) {
	return s.closedRoomIDs, nil
}

func (s *stubRoomRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

// stubParticipantRepo is an in-memory ParticipantRepository.
type stubParticipantRepo struct {
	byID          map[string]*domain.ParticipantSession
	created       []*domain.ParticipantSession
	getErr        error
	listErr       error
	leftCalls     []string
	kickCalls     []string
	kickErr       error
	clearCalls    []string
	mutedStates   map[string]bool
	mutedSetOrder []bool
}

// activeParticipantRepo returns a participant stub in which the given session
// ids are active (not left) members of roomID — the state StartStream's
// post-insert broadcaster re-check expects for a streaming owner.
func activeParticipantRepo(roomID string, ids ...string) *stubParticipantRepo {
	s := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{}}
	for _, id := range ids {
		s.byID[id] = &domain.ParticipantSession{ParticipantSessionID: id, RoomID: roomID, Role: "owner"}
	}
	return s
}

func (s *stubParticipantRepo) Create(ctx context.Context, p *domain.ParticipantSession) error {
	if s.byID == nil {
		s.byID = map[string]*domain.ParticipantSession{}
	}
	s.byID[p.ParticipantSessionID] = p
	s.created = append(s.created, p)
	return nil
}

// CreateIfCapacity mirrors the SQLite repository: it counts active sessions of
// the room and rejects the insert with domain.ErrRoomFull at the cap.
func (s *stubParticipantRepo) CreateIfCapacity(ctx context.Context, p *domain.ParticipantSession, maxActive int) error {
	active := 0
	for _, existing := range s.byID {
		if existing.RoomID == p.RoomID && existing.LeftAt == nil {
			active++
		}
	}
	if active >= maxActive {
		return domain.ErrRoomFull
	}
	return s.Create(ctx, p)
}

func (s *stubParticipantRepo) GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	p, ok := s.byID[id]
	if !ok {
		return nil, domain.ErrParticipantNotFound
	}
	return p, nil
}

func (s *stubParticipantRepo) SetLeftAt(ctx context.Context, id string) error {
	s.leftCalls = append(s.leftCalls, id)
	return nil
}

// Kick mirrors the SQLite repository: it sets left_at and kicked = 1.
func (s *stubParticipantRepo) Kick(ctx context.Context, id string) error {
	s.kickCalls = append(s.kickCalls, id)
	if s.kickErr != nil {
		return s.kickErr
	}
	p, ok := s.byID[id]
	if !ok {
		return domain.ErrParticipantNotFound
	}
	left := time.Now().UTC()
	p.LeftAt = &left
	p.Kicked = true
	return nil
}

// ClearLeftAtIfCapacity mirrors the SQLite repository: a kicked participant is
// never reactivated (ErrParticipantKicked), an already-active participant is an
// idempotent success, otherwise it counts active sessions of the room and
// rejects with domain.ErrRoomFull at the cap.
func (s *stubParticipantRepo) ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error {
	p, ok := s.byID[id]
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
	for _, existing := range s.byID {
		if existing.RoomID == p.RoomID && existing.LeftAt == nil {
			active++
		}
	}
	if active >= maxActive {
		return domain.ErrRoomFull
	}
	p.LeftAt = nil
	s.clearCalls = append(s.clearCalls, id)
	return nil
}

func (s *stubParticipantRepo) SetMutedByOwner(ctx context.Context, participantSessionID string, muted bool) error {
	if s.mutedStates == nil {
		s.mutedStates = map[string]bool{}
	}
	s.mutedStates[participantSessionID] = muted
	s.mutedSetOrder = append(s.mutedSetOrder, muted)
	return nil
}

func (s *stubParticipantRepo) ListActiveByRoom(ctx context.Context, roomID string) ([]domain.ParticipantSession, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	var active []domain.ParticipantSession
	for _, p := range s.byID {
		if p.RoomID == roomID && p.LeftAt == nil {
			active = append(active, *p)
		}
	}
	return active, nil
}

func (s *stubParticipantRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

// stubStreamRepo is an in-memory StreamRepository. A mutex guards its maps and
// slices: ClaimActiveStream of stubRoomRepo writes the claim row while holding
// that stub's lock, and tests read the recorded calls afterwards.
type stubStreamRepo struct {
	mu        sync.Mutex
	streams   map[string]*domain.StreamSession
	ended     []string
	created   []*domain.StreamSession
	createErr error
	// createErrAfter lets that many Create calls succeed before createErr
	// applies, modelling a repository that accepted the claim row and fails
	// later writes. Zero means createErr applies to every call.
	createErrAfter int
	createCalls    int
	endErr         error
	events         *[]string
}

func (s *stubStreamRepo) Create(ctx context.Context, st *domain.StreamSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createCalls++
	if s.createErr != nil && (s.createErrAfter == 0 || s.createCalls > s.createErrAfter) {
		return s.createErr
	}
	if s.streams == nil {
		s.streams = map[string]*domain.StreamSession{}
	}
	s.streams[st.StreamSessionID] = st
	s.created = append(s.created, st)
	return nil
}

func (s *stubStreamRepo) GetByID(ctx context.Context, id string) (*domain.StreamSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.streams[id]
	if !ok {
		return nil, domain.ErrStreamNotActive
	}
	return st, nil
}

func (s *stubStreamRepo) GetByIngressID(ctx context.Context, ingressID string) (*domain.StreamSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.streams {
		if st.IngressID != nil && *st.IngressID == ingressID {
			return st, nil
		}
	}
	return nil, domain.ErrStreamNotActive
}

func (s *stubStreamRepo) GetActiveByRoom(ctx context.Context, roomID string) (*domain.StreamSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.streams {
		if st.RoomID == roomID && st.EndedAt == nil {
			return st, nil
		}
	}
	return nil, domain.ErrStreamNotActive
}

func (s *stubStreamRepo) SetState(ctx context.Context, id string, state string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.streams[id]; ok {
		st.State = state
	}
	return nil
}

func (s *stubStreamRepo) End(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = append(s.ended, id)
	if s.events != nil {
		*s.events = append(*s.events, "end_stream")
	}
	if s.endErr != nil {
		return s.endErr
	}
	if st, ok := s.streams[id]; ok {
		now := time.Now().UTC()
		st.EndedAt = &now
		st.State = "stopped"
	}
	return nil
}

func (s *stubStreamRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

// stubLiveKit is a LiveKitRoomService fake.
type stubLiveKit struct {
	muteCalls    []string
	muteErr      error
	metadata     []string
	metadataErr  error
	removeCalls  []string
	removeErr    error
	removeErrFor map[string]error
}

func (s *stubLiveKit) MuteParticipantTrack(ctx context.Context, roomName, identity string, muted bool) error {
	s.muteCalls = append(s.muteCalls, identity)
	return s.muteErr
}

func (s *stubLiveKit) UpdateParticipantMetadata(ctx context.Context, roomName, identity string, metadata string) error {
	s.metadata = append(s.metadata, metadata)
	return s.metadataErr
}

func (s *stubLiveKit) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	s.removeCalls = append(s.removeCalls, identity)
	if s.removeErrFor != nil {
		if err, ok := s.removeErrFor[identity]; ok {
			return err
		}
	}
	return s.removeErr
}

// stubIngress is an IngressManager fake.
type stubIngress struct {
	created   []string
	createErr error
	retired   []string
	retireErr error
	result    *lk.IngressResult
	deleted   []string
	deleteErr error
	events    *[]string
	onCreate  func()
	onDelete  func()
}

func (s *stubIngress) CreateWHIPIngress(ctx context.Context, roomID string) (*lk.IngressResult, error) {
	s.created = append(s.created, roomID)
	if s.onCreate != nil {
		s.onCreate()
	}
	if s.createErr != nil {
		return nil, s.createErr
	}
	if s.result != nil {
		return s.result, nil
	}
	return &lk.IngressResult{
		IngressID:           "ing-" + roomID,
		StreamKey:           "key-" + roomID,
		URL:                 "https://whip.test/" + roomID,
		ParticipantIdentity: lk.StreamIdentityPrefix + roomID,
	}, nil
}

func (s *stubIngress) DeleteIngress(ctx context.Context, ingressID string) error {
	if s.onDelete != nil {
		s.onDelete()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.deleted = append(s.deleted, ingressID)
	if s.events != nil {
		*s.events = append(*s.events, "delete_ingress")
	}
	return s.deleteErr
}

func strPtr(s string) *string { return &s }

// stubStreamEnder is a StreamEnder fake: it records the streams handed to it
// and returns err without touching any repository.
type stubStreamEnder struct {
	calls []*domain.StreamSession
	err   error
}

func (s *stubStreamEnder) EndActiveStream(ctx context.Context, stream *domain.StreamSession) error {
	s.calls = append(s.calls, stream)
	return s.err
}

func (r *stubParticipantRepo) GetByPublicID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	for _, p := range r.byID {
		if p.PublicID == id {
			return p, nil
		}
	}
	return nil, domain.ErrParticipantNotFound
}

func (*stubRoomRepo) UpdateBroadcast(context.Context, string, repository.BroadcastUpdate) error {
	panic("unexpected broadcast update")
}

func (s *stubIngress) RetireRoomIngress(ctx context.Context, room string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.retired = append(s.retired, room)
	if s.events != nil {
		*s.events = append(*s.events, "retire_room_ingress")
	}
	return s.retireErr
}
