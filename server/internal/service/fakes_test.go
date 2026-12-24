package service

import (
	"context"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// stubRoomRepo is an in-memory RoomRepository used by the service-layer tests.
type stubRoomRepo struct {
	rooms       map[string]*domain.Room
	activeCount int
	created     []*domain.Room
}

func (s *stubRoomRepo) Create(ctx context.Context, room *domain.Room) error {
	if s.rooms == nil {
		s.rooms = map[string]*domain.Room{}
	}
	s.rooms[room.RoomID] = room
	s.created = append(s.created, room)
	return nil
}

func (s *stubRoomRepo) GetByID(ctx context.Context, roomID string) (*domain.Room, error) {
	r, ok := s.rooms[roomID]
	if !ok {
		return nil, domain.ErrRoomNotFound
	}
	return r, nil
}

func (s *stubRoomRepo) SetActiveStream(ctx context.Context, roomID string, streamSessionID *string) error {
	r, ok := s.rooms[roomID]
	if !ok {
		return domain.ErrRoomNotFound
	}
	r.ActiveStreamSessionID = streamSessionID
	return nil
}

func (s *stubRoomRepo) SetStatus(ctx context.Context, roomID string, status string) error {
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

// stubParticipantRepo is an in-memory ParticipantRepository.
type stubParticipantRepo struct {
	byID          map[string]*domain.ParticipantSession
	created       []*domain.ParticipantSession
	leftCalls     []string
	clearCalls    []string
	mutedStates   map[string]bool
	mutedSetOrder []bool
}

func (s *stubParticipantRepo) Create(ctx context.Context, p *domain.ParticipantSession) error {
	if s.byID == nil {
		s.byID = map[string]*domain.ParticipantSession{}
	}
	s.byID[p.ParticipantSessionID] = p
	s.created = append(s.created, p)
	return nil
}

func (s *stubParticipantRepo) GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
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

func (s *stubParticipantRepo) ClearLeftAt(ctx context.Context, id string) error {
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
	return nil, nil
}

// stubStreamRepo is an in-memory StreamRepository.
type stubStreamRepo struct {
	streams map[string]*domain.StreamSession
	ended   []string
	created []*domain.StreamSession
}

func (s *stubStreamRepo) Create(ctx context.Context, st *domain.StreamSession) error {
	if s.streams == nil {
		s.streams = map[string]*domain.StreamSession{}
	}
	s.streams[st.StreamSessionID] = st
	s.created = append(s.created, st)
	return nil
}

func (s *stubStreamRepo) GetByID(ctx context.Context, id string) (*domain.StreamSession, error) {
	st, ok := s.streams[id]
	if !ok {
		return nil, domain.ErrStreamNotActive
	}
	return st, nil
}

func (s *stubStreamRepo) GetByIngressID(ctx context.Context, ingressID string) (*domain.StreamSession, error) {
	for _, st := range s.streams {
		if st.IngressID != nil && *st.IngressID == ingressID {
			return st, nil
		}
	}
	return nil, domain.ErrStreamNotActive
}

func (s *stubStreamRepo) GetActiveByRoom(ctx context.Context, roomID string) (*domain.StreamSession, error) {
	for _, st := range s.streams {
		if st.RoomID == roomID && st.EndedAt == nil {
			return st, nil
		}
	}
	return nil, domain.ErrStreamNotActive
}

func (s *stubStreamRepo) SetState(ctx context.Context, id string, state string) error {
	if st, ok := s.streams[id]; ok {
		st.State = state
	}
	return nil
}

func (s *stubStreamRepo) End(ctx context.Context, id string) error {
	s.ended = append(s.ended, id)
	if st, ok := s.streams[id]; ok {
		now := time.Now().UTC()
		st.EndedAt = &now
		st.State = "stopped"
	}
	return nil
}

// stubLiveKit is a LiveKitRoomService fake.
type stubLiveKit struct {
	muteCalls   []string
	muteErr     error
	metadata    []string
	metadataErr error
}

func (s *stubLiveKit) MuteParticipantTrack(ctx context.Context, roomName, identity string, muted bool) error {
	s.muteCalls = append(s.muteCalls, identity)
	return s.muteErr
}

func (s *stubLiveKit) UpdateParticipantMetadata(ctx context.Context, roomName, identity string, metadata string) error {
	s.metadata = append(s.metadata, metadata)
	return s.metadataErr
}

// stubIngress is an IngressDeleter fake.
type stubIngress struct {
	deleted   []string
	deleteErr error
}

func (s *stubIngress) DeleteIngress(ctx context.Context, ingressID string) error {
	s.deleted = append(s.deleted, ingressID)
	return s.deleteErr
}

func strPtr(s string) *string { return &s }
