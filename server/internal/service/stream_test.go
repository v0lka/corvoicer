package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func newRoomWithOwner(roomID, ownerID string) *domain.Room {
	return &domain.Room{
		RoomID:         roomID,
		Status:         "open",
		OwnerSessionID: ownerID,
		// Future expiry: the expiry gate in StartStream must not fire in tests
		// that exercise other guards (mirror Join/Rejoin's gate order).
		ExpiresAt: time.Now().UTC().Add(time.Hour),
	}
}

func TestStartStreamRequiresOwner(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	// nil ingress: reaching it would panic, proving the guard fires first.
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "member-1"); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("expected ErrNotOwner, got %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatal("slot must stay free after a rejected start")
	}
}

// TestStartStreamRejectsClosedRoom pins the room-status gate: a closed room
// rejects new stream starts with ErrRoomClosed (surfaced by the handler as
// 410 ROOM_UNAVAILABLE), aligning StartStream with Join/Rejoin so a start
// racing a room close cannot bring a fresh ingress into a closed room.
func TestStartStreamRejectsClosedRoom(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.Status = "closed"
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	// nil ingress: reaching it would panic, proving the guard fires first.
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); !errors.Is(err, domain.ErrRoomClosed) {
		t.Fatalf("expected ErrRoomClosed, got %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatal("slot must stay free after a rejected start")
	}
}

// TestStartStreamRejectsExpiredRoom pins the expiry gate: an expired-but-open
// room (the cleanup reap has not caught up yet, or DeleteExpired failed)
// rejects new stream starts with ErrRoomExpired (surfaced by the handler as
// 410 ROOM_EXPIRED) — the same gates Join/Rejoin apply, so a fresh WHIP
// ingress cannot start in a room whose joins already answer 410.
func TestStartStreamRejectsExpiredRoom(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	// nil ingress: reaching it would panic, proving the guard fires first.
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); !errors.Is(err, domain.ErrRoomExpired) {
		t.Fatalf("expected ErrRoomExpired, got %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatal("slot must stay free after a rejected start")
	}
}

func TestStartStreamRejectsOccupiedSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	room.ActiveStreamSessionID = strPtr("existing-stream")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); !errors.Is(err, domain.ErrStreamSlotOccupied) {
		t.Fatalf("expected ErrStreamSlotOccupied, got %v", err)
	}
	if *room.ActiveStreamSessionID != "existing-stream" {
		t.Fatal("occupied slot must not be overwritten")
	}
}

func TestStartStreamRequiresExistingRoom(t *testing.T) {
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{}}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

	if _, err := svc.StartStream(context.Background(), "missing-room", "owner-1"); !errors.Is(err, domain.ErrRoomNotFound) {
		t.Fatalf("expected ErrRoomNotFound, got %v", err)
	}
}

func TestStopStreamRequiresBroadcaster(t *testing.T) {
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {StreamSessionID: "s1", RoomID: "room-a", ParticipantSessionID: "broadcaster-1", State: "starting"},
	}}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": newRoomWithOwner("room-a", "owner-1")}}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, nil, "")

	if err := svc.StopStream(context.Background(), "room-a", "member-1", "s1"); !errors.Is(err, domain.ErrNotBroadcaster) {
		t.Fatalf("expected ErrNotBroadcaster, got %v", err)
	}
	if len(streams.ended) != 0 {
		t.Fatal("a rejected stop must not end the stream")
	}
}

func TestStopStreamRejectsUnknownStream(t *testing.T) {
	svc := NewStreamService(&stubRoomRepo{}, &stubParticipantRepo{}, &stubStreamRepo{}, nil, "")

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
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, nil, "")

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
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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
	// A lost response can leave an endpoint behind, so the room's ingress is
	// retired before the claim is released.
	if len(ingress.retired) != 1 || ingress.retired[0] != "room-a" {
		t.Fatalf("want one room ingress retirement attempt, got %v", ingress.retired)
	}
}

// TestStartStreamIngressFailureRetainsSlotWhenIngressRetirementFails pins the
// retirement-failure branch: RetireRoomIngress fails in production on a
// ListIngress or DeleteIngress error or an incomplete record, and an
// unconfirmed retirement must keep the slot claimed for the worker instead of
// releasing a slot whose ingress may still exist, while the interrupted
// preparation is queued as `recovering`.
func TestStartStreamIngressFailureRetainsSlotWhenIngressRetirementFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	streams := &stubStreamRepo{}
	var events []string
	rooms := &stubRoomRepo{
		rooms:        map[string]*domain.Room{"room-a": room},
		claimStreams: streams,
		events:       &events,
	}
	ingress := &stubIngress{
		createErr: errors.New("livekit unavailable"),
		retireErr: errors.New("list ingress: unavailable"),
		events:    &events,
	}
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if len(ingress.retired) != 1 || ingress.retired[0] != "room-a" {
		t.Fatalf("want one room ingress retirement attempt, got %v", ingress.retired)
	}
	if len(streams.created) != 1 {
		t.Fatalf("want only the claim row, got %v", streams.created)
	}
	if room.ActiveStreamSessionID == nil || *room.ActiveStreamSessionID != streams.created[0].StreamSessionID {
		t.Fatal("an unconfirmed ingress retirement must keep the slot claimed for the worker")
	}
	for _, event := range events {
		if event == "clear_active_stream" {
			t.Fatalf("the slot must not be released while the ingress may still exist, events = %v", events)
		}
	}
	if streams.created[0].State != "recovering" {
		t.Fatalf("claim row must be queued as recovering, got %q", streams.created[0].State)
	}
}

// TestStartStreamIngressFailureReleasesSlotWhenEndFails guards the
// compensation path: a failed streams.End must still release the slot instead
// of leaving the room stuck at 409 STREAM_SLOT_OCCUPIED, and the interrupted
// preparation must end up visible to the retirement worker as `recovering`.
func TestStartStreamIngressFailureReleasesSlotWhenEndFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	streams := &stubStreamRepo{endErr: errors.New("database is locked")}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}, claimStreams: streams}
	ingress := &stubIngress{createErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("a failed End must not keep the slot claimed, got %q", *room.ActiveStreamSessionID)
	}
	if len(streams.ended) != 1 {
		t.Fatalf("releasePreparation must attempt End, got %v", streams.ended)
	}
	// The claim recorded its `provisioning` row atomically, so recovery marks
	// that row `recovering` instead of creating a second one.
	if len(streams.created) != 1 {
		t.Fatalf("want only the claim row, got %v", streams.created)
	}
	if streams.created[0].State != "recovering" {
		t.Fatalf("claim row must be marked recovering, got %q", streams.created[0].State)
	}
}

// TestStartStreamRecordsRecoveryRowForLegacyClaimWithoutRow guards the
// defensive branch of queueRecovery: a claim recorded without a row (a legacy
// claim, or a row removed outside the service) still becomes visible to the
// retirement worker. A claim taken through the real repository always records
// its `provisioning` row in the same transaction.
func TestStartStreamRecordsRecoveryRowForLegacyClaimWithoutRow(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	// claimStreams is nil on purpose: the claim takes the slot but records no
	// row, reproducing the legacy state this fallback exists for.
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{endErr: errors.New("database is locked")}
	ingress := &stubIngress{createErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if len(streams.created) != 1 || streams.created[0].State != "recovering" {
		t.Fatalf("recovery must record a recovering row for a row-less claim, got %v", streams.created)
	}
}

// TestStartStreamLeavesEndedRowForRecoveryWhenSlotReleaseFails pins the case
// where the preparation row already ended but releasing the slot failed: the
// row keeps its terminal state and the retirement worker still selects it
// through the room's slot, so recovery must not mark it `recovering`.
func TestStartStreamLeavesEndedRowForRecoveryWhenSlotReleaseFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	streams := &stubStreamRepo{}
	rooms := &stubRoomRepo{
		rooms:        map[string]*domain.Room{"room-a": room},
		claimStreams: streams,
		clearErr:     errors.New("database is locked"),
	}
	ingress := &stubIngress{createErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when ingress creation fails")
	}
	if room.ActiveStreamSessionID == nil {
		t.Fatal("a failed slot release must keep the slot for the retirement worker")
	}
	if len(streams.created) != 1 {
		t.Fatalf("want only the claim row, got %v", streams.created)
	}
	if row := streams.created[0]; row.State != "stopped" || row.EndedAt == nil {
		t.Fatalf("ended preparation must keep its terminal state, got state=%q ended_at=%v", row.State, row.EndedAt)
	}
}

// TestStartStreamClassifiesLostClaim pins the error mapping for a lost claim:
// only a genuinely occupied slot (or an unreadable room) yields
// ErrStreamSlotOccupied; a closed or expired room, a departed, kicked or
// foreign participant, or a stale version surfaces the matching domain error.
//
// Room state and membership are checked before the broadcast version because
// the broadcast_close and broadcast_exit triggers bump broadcast_version in
// the same commit as a room close, an owner leave and a kick. The cases below
// bump the version the way those triggers do, so they would fail if the
// version check came first.
func TestStartStreamClassifiesLostClaim(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(room *domain.Room, participants *stubParticipantRepo)
		atClaim func(room *domain.Room, participants *stubParticipantRepo)
		want    error
	}{
		{
			name:    "stale broadcast version",
			setup:   func(room *domain.Room, _ *stubParticipantRepo) { room.BroadcastVersion = 2 },
			atClaim: func(room *domain.Room, _ *stubParticipantRepo) { room.BroadcastVersion = 3 },
			want:    domain.ErrBroadcastVersion,
		},
		{
			name: "broadcast control revoked",
			atClaim: func(room *domain.Room, _ *stubParticipantRepo) {
				room.BroadcastState = "revoking"
				room.BroadcastVersion++
			},
			want: domain.ErrBroadcastVersion,
		},
		{
			name: "room closed",
			atClaim: func(room *domain.Room, _ *stubParticipantRepo) {
				room.Status = "closed"
				// The broadcast_close trigger bumps the version in the same
				// commit as the status change.
				room.BroadcastVersion++
			},
			want: domain.ErrRoomClosed,
		},
		{
			name: "room expired",
			atClaim: func(room *domain.Room, _ *stubParticipantRepo) {
				room.ExpiresAt = time.Now().UTC().Add(-time.Hour)
			},
			want: domain.ErrRoomExpired,
		},
		{
			name: "broadcaster departed",
			atClaim: func(room *domain.Room, participants *stubParticipantRepo) {
				left := time.Now().UTC()
				participants.byID["owner-1"].LeftAt = &left
				// The broadcast_exit trigger bumps the version in the same
				// commit as the leave.
				room.BroadcastVersion++
			},
			want: domain.ErrNotOwner,
		},
		{
			name: "broadcaster kicked",
			atClaim: func(room *domain.Room, participants *stubParticipantRepo) {
				participants.byID["owner-1"].Kicked = true
				room.BroadcastVersion++
			},
			want: domain.ErrNotOwner,
		},
		{
			name: "foreign participant",
			atClaim: func(_ *domain.Room, participants *stubParticipantRepo) {
				participants.byID["owner-1"].RoomID = "room-b"
			},
			want: domain.ErrNotOwner,
		},
		{
			name: "genuinely occupied",
			want: domain.ErrStreamSlotOccupied,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			room := newRoomWithOwner("room-a", "owner-1")
			participants := activeParticipantRepo("room-a", "owner-1")
			if tc.setup != nil {
				tc.setup(room, participants)
			}
			rooms := &stubRoomRepo{
				rooms:    map[string]*domain.Room{"room-a": room},
				claimErr: domain.ErrStreamSlotOccupied,
				onClaim: func() {
					if tc.atClaim != nil {
						tc.atClaim(room, participants)
					}
				},
			}
			svc := NewStreamService(rooms, participants, &stubStreamRepo{}, &stubIngress{}, "")

			version := room.BroadcastVersion
			_, err := svc.StartWithVersion(context.Background(), "room-a", "owner-1", &version)
			if !errors.Is(err, tc.want) {
				t.Fatalf("StartWithVersion error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestStartStreamStreamRowFailureQueuesRecoveryWhenStopRecordAlsoFails pins
// the last resort of the stream-row failure path: when the pending-retirement
// row cannot be recorded either, the interrupted preparation is handed to the
// worker as `recovering` instead of vanishing while the slot stays claimed.
func TestStartStreamStreamRowFailureQueuesRecoveryWhenStopRecordAlsoFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	streams := &stubStreamRepo{createErr: errors.New("database is locked"), createErrAfter: 1}
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}, claimStreams: streams}
	ingress := &stubIngress{deleteErr: errors.New("livekit unavailable")}
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); err == nil {
		t.Fatal("StartStream must fail when the stream row cannot be inserted")
	}
	if len(ingress.deleted) != 1 {
		t.Fatalf("want one ingress deletion attempt, got %v", ingress.deleted)
	}
	if len(streams.created) != 1 {
		t.Fatalf("want only the claim row, got %v", streams.created)
	}
	if row := streams.created[0]; row.State != "recovering" {
		t.Fatalf("claim row must be queued as recovering, got %q", row.State)
	}
	if room.ActiveStreamSessionID == nil {
		t.Fatal("the slot must stay claimed while the ingress may still exist")
	}
}

func TestStartStreamStreamRowFailureDeletesIngressAndReleasesSlot(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{createErr: errors.New("insert failed")}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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

// TestStartStreamAbortsWhenBroadcasterLeftDuringStart pins the claim→insert
// window: LeaveRoom resolves the stream from the room's slot and cannot see a
// claimed-but-not-yet-inserted row, so a broadcaster leave landing between
// ClaimActiveStream and the row insert would otherwise leak the slot and the
// live ingress. StartStream re-checks the broadcaster after the insert and
// runs the full termination sequence when the session has left (or is gone).
func TestStartStreamAbortsWhenBroadcasterLeftDuringStart(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	leftAt := time.Now().UTC()
	participants := &stubParticipantRepo{byID: map[string]*domain.ParticipantSession{
		"owner-1": {ParticipantSessionID: "owner-1", RoomID: "room-a", Role: "owner", LeftAt: &leftAt},
	}}
	streams := &stubStreamRepo{}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, participants, streams, ingress, "")

	if _, err := svc.StartStream(context.Background(), "room-a", "owner-1"); !errors.Is(err, domain.ErrBroadcasterGone) {
		t.Fatalf("expected ErrBroadcasterGone, got %v", err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released after the broadcaster-left abort, got %q", *room.ActiveStreamSessionID)
	}
	if len(streams.ended) != 1 {
		t.Fatalf("the stream row must be ended, got %v", streams.ended)
	}
	if len(ingress.deleted) != 1 || ingress.deleted[0] != "ing-room-a" {
		t.Fatalf("the ingress must be deleted, got %v", ingress.deleted)
	}
}

func TestStartStreamFailsClosedWhenBroadcasterCheckFails(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	participants := &stubParticipantRepo{getErr: errors.New("db unavailable")}
	streams := &stubStreamRepo{}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, participants, streams, ingress, "")

	res, err := svc.StartStream(context.Background(), "room-a", "owner-1")
	if !errors.Is(err, domain.ErrBroadcasterGone) || res != nil || room.ActiveStreamSessionID != nil || len(ingress.deleted) != 1 {
		t.Fatal("failed authorization recheck must discard credentials and ingress")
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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, &stubStreamRepo{}, ingress, "")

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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
	svc := NewStreamService(rooms, activeParticipantRepo("room-a", "owner-1"), streams, ingress, "")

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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

func TestEndActiveStreamRetainsSlotWhenIngressDeleteFails(t *testing.T) {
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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

	if err := svc.EndActiveStream(context.Background(), streams.streams["s1"]); err == nil || len(streams.ended) != 0 || room.ActiveStreamSessionID == nil || streams.streams["s1"].State != "stopping" {
		t.Fatal("unconfirmed ingress deletion must block the next source")
	}
}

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

	if err := svc.EndActiveStreamByIngress(context.Background(), "ing-1"); err != nil {
		t.Fatalf("EndActiveStreamByIngress returned error: %v", err)
	}
	if len(ingress.deleted) != 1 {
		t.Fatalf("webhook must retire the WHIP key, got %v", ingress.deleted)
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
	ingress := &stubIngress{onDelete: cancel}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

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
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

	err := svc.EndActiveStream(context.Background(), streams.streams["s1"])
	if !errors.Is(err, endErr) {
		t.Fatalf("EndActiveStream must surface the streams.End failure (%v), got %v", endErr, err)
	}
	if room.ActiveStreamSessionID != nil {
		t.Fatalf("slot must be released even when streams.End fails, got %v", *room.ActiveStreamSessionID)
	}
}

func TestEndActiveStreamByIngressUnknownIngress(t *testing.T) {
	svc := NewStreamService(&stubRoomRepo{}, &stubParticipantRepo{}, &stubStreamRepo{}, &stubIngress{}, "")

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

// TestRetryStopEndsRecoveringRowWhoseSlotWasReleased covers the recovering
// branch after releasePreparation released the slot while streams.End failed:
// the row keeps ended_at NULL with no room pointing at it, so the worker must
// close it — without retiring an Ingress a newer broadcast may own by then.
func TestRetryStopEndsRecoveringRowWhoseSlotWasReleased(t *testing.T) {
	room := newRoomWithOwner("room-a", "owner-1")
	rooms := &stubRoomRepo{rooms: map[string]*domain.Room{"room-a": room}}
	streams := &stubStreamRepo{streams: map[string]*domain.StreamSession{
		"s1": {
			StreamSessionID:      "s1",
			RoomID:               "room-a",
			ParticipantSessionID: "owner-1",
			State:                "recovering",
			IngressID:            strPtr("ing-1"),
		},
	}}
	ingress := &stubIngress{}
	svc := NewStreamService(rooms, &stubParticipantRepo{}, streams, ingress, "")

	if err := svc.retryStop(context.Background(), "s1"); err != nil {
		t.Fatalf("retryStop returned error: %v", err)
	}
	if len(streams.ended) != 1 || streams.ended[0] != "s1" {
		t.Fatalf("retryStop must end the orphaned recovering row, ended = %v", streams.ended)
	}
	if len(ingress.retired) != 0 {
		t.Fatalf("retryStop must not retire the room ingress of a newer broadcast, retired = %v", ingress.retired)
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
