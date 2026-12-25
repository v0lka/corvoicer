package service

import (
	"context"
	"errors"
	"sync"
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

// TestStartStreamConcurrentSingleWinner races two StartStream calls for the
// same room: the atomic claim guarantees exactly one winner and one
// ErrStreamSlotOccupied loser, with a single ingress and a single stream row.
func TestStartStreamConcurrentSingleWinner(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, streams, ingress, "")

	const callers = 2
	var wg sync.WaitGroup
	results := make([]*StartStreamResult, callers)
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.StartStream(context.Background(), "room-a", "owner-1")
		}(i)
	}
	wg.Wait()

	successes, occupied := 0, 0
	for i := 0; i < callers; i++ {
		switch {
		case errs[i] == nil && results[i] != nil:
			successes++
		case errors.Is(errs[i], domain.ErrStreamSlotOccupied):
			occupied++
		default:
			t.Fatalf("caller %d: unexpected outcome result=%v err=%v", i, results[i], errs[i])
		}
	}
	if successes != 1 || occupied != 1 {
		t.Fatalf("want exactly one success and one ErrStreamSlotOccupied, got successes=%d occupied=%d", successes, occupied)
	}
	if len(streams.created) != 1 {
		t.Fatalf("want exactly one stream session row, got %d", len(streams.created))
	}
	if len(ingress.created) != 1 {
		t.Fatalf("want exactly one ingress created, got %d", len(ingress.created))
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != streams.created[0].StreamSessionID {
		t.Fatalf("slot must hold the winning stream id, got %v", room.ActiveStreamSessionID)
	}
}

func TestStartStreamIngressFailureReleasesSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{}
	ingress := &stubIngress{createErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released after ingress failure, got %q", *room.ActiveStreamSessionID)
	}
	if len(streams.created) != 0 {
		t.Fatalf("no stream session row may be created, got %d", len(streams.created))
	}
	if len(ingress.created) != 1 {
		t.Fatalf("want one ingress attempt, got %d", len(ingress.created))
	}
}

func TestStartStreamStreamRowFailureDeletesIngressAndReleasesSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{createErr: errors.New("insert failed")}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when the stream row cannot be inserted")
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released after stream row failure, got %q", *room.ActiveStreamSessionID)
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-room-a" {
		t.Fatalf("expected the ingress to be deleted, got %v", ingress.deleted)
	}
}

// TestStartStreamIngressFailureReleasesSlotOnDetachedContext guards finding #1:
// when the request context dies while CreateWHIPIngress is in flight, the claim
// must still be released on a detached bounded context.
func TestStartStreamIngressFailureReleasesSlotOnDetachedContext(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ingress := &stubIngress{
		createErr: context.Canceled,
		onCreate:  cancel, // request context dies during the LiveKit call
	}
	svc := NewStreamService(rooms, &stubStreamRepo{}, ingress, "")

	if _, err := svc.StartStream(ctx, "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released on a detached context, got %q", *room.ActiveStreamSessionID)
	}
}

// TestStartStreamRowFailureCompensatesOnDetachedContext guards finding #1 for
// the stream-row insert path: both compensations (delete ingress and release
// the claim) must run even after the request context is cancelled.
func TestStartStreamRowFailureCompensatesOnDetachedContext(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ingress := &stubIngress{onCreate: cancel} // context dies right after ingress creation
	streams := &stubStreamRepo{createErr: errors.New("insert failed")}
	svc := NewStreamService(rooms, streams, ingress, "")

	if _, err := svc.StartStream(ctx, "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when the stream row cannot be inserted")
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-room-a" {
		t.Fatalf("ingress must be deleted on a detached context, got %v", ingress.deleted)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released on a detached context, got %q", *room.ActiveStreamSessionID)
	}
}

// TestStopStreamRejectsForeignRoom guards the room guard: a stream session of
// another room must not be ended through this room's stop endpoint.
func TestStopStreamRejectsForeignRoom(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               "room-b",
			ParticipantSessionID: "owner-1",
			State:                "starting",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.StopStream(context.Background(), "room-a", "owner-1", "s1"); !errors.Is(err, domain.ErrStreamNotActive) {
		t.Fatalf("expected ErrStreamNotActive for a foreign room, got %v", err)
	}
	if len(ingress.deleted) != 0 || len(streams.ended) != 0 {
		t.Fatalf("a rejected stop must have no side effects: deleted=%v ended=%v", ingress.deleted, streams.ended)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "s1" {
		t.Fatalf("slot must stay occupied, got %v", room.ActiveStreamSessionID)
	}
}

// TestStopStreamRunsDeleteEndClearInOrder proves StopStream delegates to
// EndActiveStream: the ingress is deleted first, then the session ended, then
// the slot cleared.
func TestStopStreamRunsDeleteEndClearInOrder(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	var events []string
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}, events: &events}
	streams := &stubStreamRepo{
		streams: map[string]*domain.StreamSession{
			"s1": {
				StreamSessionID:      "s1",
				RoomID:               "room-a",
				ParticipantSessionID: "owner-1",
				State:                "starting",
				IngressID:            strPtr("ing-1"),
			},
		},
		events: &events,
	}
	ingress := &stubIngress{events: &events}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.StopStream(context.Background(), "room-a", "owner-1", "s1"); err != nil {
		t.Fatalf("StopStream returned error: %v", err)
	}
	assertEventOrder(t, events, "delete_ingress", "end_stream", "clear_active_stream")
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-1" {
		t.Fatalf("expected ingress ing-1 deleted, got %v", ingress.deleted)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be freed, got %v", *room.ActiveStreamSessionID)
	}
}

// TestEndActiveStreamRunsDeleteEndClearInOrder pins the single termination
// sequence: DeleteIngress -> streams.End -> rooms.ClearActiveStream.
func TestEndActiveStreamRunsDeleteEndClearInOrder(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	var events []string
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}, events: &events}
	streams := &stubStreamRepo{
		streams: map[string]*domain.StreamSession{
			"s1": {
				StreamSessionID:      "s1",
				RoomID:               "room-a",
				ParticipantSessionID: "owner-1",
				State:                "starting",
				IngressID:            strPtr("ing-1"),
			},
		},
		events: &events,
	}
	ingress := &stubIngress{events: &events}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.EndActiveStream(context.Background(), streams.streams["s1"]); err != nil {
		t.Fatalf("EndActiveStream returned error: %v", err)
	}
	assertEventOrder(t, events, "delete_ingress", "end_stream", "clear_active_stream")
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 ended, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be cleared, got %v", *room.ActiveStreamSessionID)
	}
}

// TestEndActiveStreamContinuesWhenIngressDeleteFails guards the log-and-continue
// rule: a LiveKit failure must not prevent the session end and slot release.
func TestEndActiveStreamContinuesWhenIngressDeleteFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               "room-a",
			ParticipantSessionID: "owner-1",
			State:                "starting",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ingress := &stubIngress{deleteErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.EndActiveStream(context.Background(), streams.streams["s1"]); err != nil {
		t.Fatalf("EndActiveStream must not fail when only the ingress delete fails, got %v", err)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 ended despite the ingress failure, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be cleared despite the ingress failure, got %v", *room.ActiveStreamSessionID)
	}
}

// TestEndActiveStreamByIngressEndsStream covers the webhook path: the session
// is resolved by ingress id and terminated through endStream. LiveKit sends
// ingress_ended after the ingress is gone, so no outbound DeleteIngress is
// issued; only the persistence cleanup runs.
func TestEndActiveStreamByIngressEndsStream(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               "room-a",
			ParticipantSessionID: "owner-1",
			State:                "starting",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.EndActiveStreamByIngress(context.Background(), "ing-1"); err != nil {
		t.Fatalf("EndActiveStreamByIngress returned error: %v", err)
	}
	if len(ingress.deleted) != 0 {
		t.Fatalf("webhook path must not call DeleteIngress, got %v", ingress.deleted)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 ended, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be cleared, got %v", *room.ActiveStreamSessionID)
	}
}

// TestEndActiveStreamPersistenceSurvivesCancelledCallerContext guards
// finding #2: the persistence steps (streams.End + ClearActiveStream) run on a
// detached bounded context, so a dead caller deadline cannot starve them.
func TestEndActiveStreamPersistenceSurvivesCancelledCallerContext(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               "room-a",
			ParticipantSessionID: "owner-1",
			State:                "starting",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ingress := &stubIngress{deleteErr: context.Canceled, onDelete: cancel}
	svc := NewStreamService(rooms, streams, ingress, "")

	if err := svc.EndActiveStream(ctx, streams.streams["s1"]); err != nil {
		t.Fatalf("EndActiveStream must persist cleanup despite a dead caller context, got %v", err)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("expected stream s1 ended, got %v", streams.ended)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("expected the slot to be cleared, got %v", *room.ActiveStreamSessionID)
	}
}

// TestEndActiveStreamReleasesSlotEvenWhenEndFails guards finding #6: a failed
// streams.End must not short-circuit the slot release.
func TestEndActiveStreamReleasesSlotEvenWhenEndFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("s1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	endErr := errors.New("database is locked")
	streams := &stubStreamRepo{
		streams: map[string]*domain.StreamSession{
			"s1": {
				StreamSessionID:      "s1",
				RoomID:               "room-a",
				ParticipantSessionID: "owner-1",
				State:                "starting",
				IngressID:            strPtr("ing-1"),
			},
		},
		endErr: endErr,
	}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, streams, ingress, "")

	err := svc.EndActiveStream(context.Background(), streams.streams["s1"])
	if !errors.Is(err, endErr) {
		t.Fatalf("EndActiveStream must surface the streams.End failure (%v), got %v", endErr, err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released even when streams.End fails, got %v", *room.ActiveStreamSessionID)
	}
}

func TestEndActiveStreamByIngressUnknownIngress(t *testing.T) {
	svc := NewStreamService(&stubRoomRepo{}, &stubStreamRepo{}, &stubIngress{}, "")

	if err := svc.EndActiveStreamByIngress(context.Background(), "missing"); !errors.Is(err, domain.ErrStreamNotActive) {
		t.Fatalf("expected ErrStreamNotActive, got %v", err)
	}
}

// assertEventOrder checks that recorded stub events equal want exactly.
func assertEventOrder(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("event sequence = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event sequence = %v, want %v", got, want)
		}
	}
}

func TestClearActiveStreamPreservesForeignSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("new-stream")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}

	if err := rooms.ClearActiveStream(context.Background(), "room-a", "old-stream"); err != nil {
		t.Fatalf("ClearActiveStream returned error: %v", err)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != "new-stream" {
		t.Fatalf("clearing a stale stream id must not release the slot, got %v", room.ActiveStreamSessionID)
	}
}
