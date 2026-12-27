package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

type fakeMessageRepo struct {
	created []*domain.ChatMessage
}

func (f *fakeMessageRepo) Create(ctx context.Context, m *domain.ChatMessage) error {
	for _, stored := range f.created {
		if stored.RoomID == m.RoomID && stored.ClientMessageID == m.ClientMessageID {
			return domain.ErrMessageDuplicate
		}
	}
	f.created = append(f.created, m)
	return nil
}

func (f *fakeMessageRepo) MatchRetry(ctx context.Context, m *domain.ChatMessage) (string, time.Time, error) {
	for _, old := range f.created {
		if old.RoomID == m.RoomID && old.ClientMessageID == m.ClientMessageID && old.ParticipantSessionID == m.ParticipantSessionID && old.Text == m.Text {
			return old.MessageID, old.CreatedAt, nil
		}
	}
	return "", time.Time{}, domain.ErrMessageDuplicate
}

func (f *fakeMessageRepo) CountByRoom(ctx context.Context, roomID string) (int, error) {
	return len(f.created), nil
}

func (f *fakeMessageRepo) DeleteOlderThan(ctx context.Context, roomID string, maxCount int) (int64, error) {
	return 0, nil
}

func (f *fakeMessageRepo) DeleteExpired(ctx context.Context, retentionDays int) (int64, error) {
	return 0, nil
}

type fakeParticipantRepo struct {
	byID map[string]*domain.ParticipantSession
}

func (f *fakeParticipantRepo) Create(ctx context.Context, p *domain.ParticipantSession) error {
	return nil
}

func (f *fakeParticipantRepo) CreateIfCapacity(ctx context.Context, p *domain.ParticipantSession, maxActive int) error {
	return nil
}

func (f *fakeParticipantRepo) GetByID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	p, ok := f.byID[id]
	if !ok {
		return nil, domain.ErrParticipantNotFound
	}
	return p, nil
}

func (f *fakeParticipantRepo) SetLeftAt(ctx context.Context, id string) error { return nil }

func (f *fakeParticipantRepo) Kick(ctx context.Context, id string) error { return nil }

func (f *fakeParticipantRepo) ClearLeftAtIfCapacity(ctx context.Context, id string, maxActive int) error {
	return nil
}

func (f *fakeParticipantRepo) SetMutedByOwner(ctx context.Context, participantSessionID string, muted bool) error {
	return nil
}

func (f *fakeParticipantRepo) ListActiveByRoom(ctx context.Context, roomID string) ([]domain.ParticipantSession, error) {
	return nil, nil
}

func (f *fakeParticipantRepo) CountActive(ctx context.Context) (int, error) { return 0, nil }

func activeParticipant(id, roomID string) *domain.ParticipantSession {
	return &domain.ParticipantSession{
		ParticipantSessionID: id,
		RoomID:               roomID,
		DisplayName:          "Alice",
		Role:                 "member",
		JoinedAt:             time.Now().UTC(),
	}
}

func TestSendMessageRejectsParticipantFromOtherRoom(t *testing.T) {
	msgs := &fakeMessageRepo{}
	participants := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p1": activeParticipant("p1", "room-a"),
	}}
	svc := NewMessageService(msgs, participants, 5000)

	_, err := svc.SendMessage(context.Background(), "room-b", "p1", "c1", "hello")
	if !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("expected ErrParticipantNotFound, got %v", err)
	}
	if len(msgs.created) != 0 {
		t.Fatalf("expected no message persisted, got %d", len(msgs.created))
	}
}

func TestSendMessageRejectsInactiveParticipant(t *testing.T) {
	left := time.Now().UTC()
	p := activeParticipant("p1", "room-a")
	p.LeftAt = &left
	msgs := &fakeMessageRepo{}
	participants := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{"p1": p}}
	svc := NewMessageService(msgs, participants, 5000)

	_, err := svc.SendMessage(context.Background(), "room-a", "p1", "c1", "hello")
	if !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatalf("expected ErrParticipantNotFound, got %v", err)
	}
	if len(msgs.created) != 0 {
		t.Fatalf("expected no message persisted, got %d", len(msgs.created))
	}
}

func TestSendMessageAllowsActiveParticipantOfRoom(t *testing.T) {
	msgs := &fakeMessageRepo{}
	participants := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p1": activeParticipant("p1", "room-a"),
	}}
	svc := NewMessageService(msgs, participants, 5000)

	res, err := svc.SendMessage(context.Background(), "room-a", "p1", "c1", "hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.MessageID == "" {
		t.Fatal("expected a message_id")
	}
	if len(msgs.created) != 1 {
		t.Fatalf("expected one persisted message, got %d", len(msgs.created))
	}
}

func TestSendMessageCountsCharactersNotBytes(t *testing.T) {
	msgs := &fakeMessageRepo{}
	participants := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p1": activeParticipant("p1", "room-a"),
	}}
	svc := NewMessageService(msgs, participants, 5000)

	// 2000 Cyrillic characters = 4000 UTF-8 bytes; must be accepted.
	okText := strings.Repeat("я", 2000)
	if _, err := svc.SendMessage(context.Background(), "room-a", "p1", "c1", okText); err != nil {
		t.Fatalf("expected 2000-character message to be accepted, got %v", err)
	}

	// 2001 characters must be rejected with a typed domain error.
	tooLong := strings.Repeat("я", 2001)
	if _, err := svc.SendMessage(context.Background(), "room-a", "p1", "c2", tooLong); !errors.Is(err, domain.ErrMessageTooLong) {
		t.Fatalf("expected ErrMessageTooLong for 2001-character message, got %v", err)
	}
	if len(msgs.created) != 1 {
		t.Fatalf("expected only the valid message to be persisted, got %d", len(msgs.created))
	}
}

func TestSendMessageRejectsEmptyText(t *testing.T) {
	msgs := &fakeMessageRepo{}
	participants := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"p1": activeParticipant("p1", "room-a"),
	}}
	svc := NewMessageService(msgs, participants, 5000)

	if _, err := svc.SendMessage(context.Background(), "room-a", "p1", "c1", ""); !errors.Is(err, domain.ErrMessageEmpty) {
		t.Fatalf("expected ErrMessageEmpty, got %v", err)
	}
	if len(msgs.created) != 0 {
		t.Fatalf("expected no message persisted, got %d", len(msgs.created))
	}
}

func TestRetryMessage(t *testing.T) {
	repo := &fakeMessageRepo{}
	sessions := &fakeParticipantRepo{byID: map[string]*domain.ParticipantSession{"a": {RoomID: "r"}, "b": {RoomID: "r"}}}
	svc := NewMessageService(repo, sessions, 5000)
	send := func(sender, text string) (*SendMessageResult, error) {
		return svc.SendMessage(t.Context(), "r", sender, "one", text)
	}
	first, err := send("a", "hello")
	if err != nil {
		t.Fatal(err)
	}
	again, err := send("a", "hello")
	if err != nil || *again != *first || len(repo.created) != 1 {
		t.Fatal("retry must return initial receipt")
	}
	for _, pair := range [][2]string{{"b", "hello"}, {"a", "changed"}} {
		if r, err := send(pair[0], pair[1]); r != nil || !errors.Is(err, domain.ErrMessageDuplicate) {
			t.Fatal("conflict accepted")
		}
	}
	now := time.Now()
	sessions.byID["a"].LeftAt = &now
	if r, err := send("a", "hello"); r != nil || !errors.Is(err, domain.ErrParticipantNotFound) {
		t.Fatal("inactive session accepted")
	}
}

func (r *fakeParticipantRepo) GetByPublicID(ctx context.Context, id string) (*domain.ParticipantSession, error) {
	return r.GetByID(ctx, id)
}
func (f *fakeMessageRepo) Chat(context.Context, string, domain.ChatCommand) (domain.ChatPage, error) {
	panic("unexpected chat command")
}
