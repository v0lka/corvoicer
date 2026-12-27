package livekit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// fakeRoomServiceClient records the requests RoomServiceClient sends so tests
// can assert the request shape, the error mapping and the call deadline
// without network access. With blockOn set to "listRooms", "list", "mute",
// "update" or "remove", the matching call waits for the context to end and
// returns its error, modelling a hung LiveKit API.
type fakeRoomServiceClient struct {
	participantsResp *livekit.ListParticipantsResponse
	roomsResp        *livekit.ListRoomsResponse
	listErr          error
	listRoomsErr     error
	muteErr          error
	updateErr        error
	removeErr        error
	blockOn          string

	listReq      *livekit.ListParticipantsRequest
	listRoomsReq *livekit.ListRoomsRequest
	muteReq      *livekit.MuteRoomTrackRequest
	updateReq    *livekit.UpdateParticipantRequest
	removeReq    *livekit.RoomParticipantIdentity

	listCalls            int
	listRoomsCalls       int
	muteCalls            int
	updateCalls          int
	removeCalls          int
	listDeadline         time.Time
	listHasDeadline      bool
	listRoomsDeadline    time.Time
	listRoomsHasDeadline bool
	muteDeadline         time.Time
	muteHasDeadline      bool
	updateDeadline       time.Time
	updateHasDeadline    bool
	removeDeadline       time.Time
	removeHasDeadline    bool
}

func (f *fakeRoomServiceClient) blockIf(ctx context.Context, stage string) error {
	if f.blockOn != stage {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeRoomServiceClient) ListParticipants(ctx context.Context, req *livekit.ListParticipantsRequest) (*livekit.ListParticipantsResponse, error) {
	f.listCalls++
	f.listReq = req
	f.listDeadline, f.listHasDeadline = ctx.Deadline()
	if err := f.blockIf(ctx, "list"); err != nil {
		return nil, err
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.participantsResp == nil {
		return &livekit.ListParticipantsResponse{}, nil
	}
	return f.participantsResp, nil
}

func (f *fakeRoomServiceClient) ListRooms(ctx context.Context, req *livekit.ListRoomsRequest) (*livekit.ListRoomsResponse, error) {
	f.listRoomsCalls++
	f.listRoomsReq = req
	f.listRoomsDeadline, f.listRoomsHasDeadline = ctx.Deadline()
	if err := f.blockIf(ctx, "listRooms"); err != nil {
		return nil, err
	}
	if f.listRoomsErr != nil {
		return nil, f.listRoomsErr
	}
	if f.roomsResp == nil {
		return &livekit.ListRoomsResponse{}, nil
	}
	return f.roomsResp, nil
}

func (f *fakeRoomServiceClient) MutePublishedTrack(ctx context.Context, req *livekit.MuteRoomTrackRequest) (*livekit.MuteRoomTrackResponse, error) {
	f.muteCalls++
	f.muteReq = req
	f.muteDeadline, f.muteHasDeadline = ctx.Deadline()
	if err := f.blockIf(ctx, "mute"); err != nil {
		return nil, err
	}
	if f.muteErr != nil {
		return nil, f.muteErr
	}
	return &livekit.MuteRoomTrackResponse{}, nil
}

func (f *fakeRoomServiceClient) UpdateParticipant(ctx context.Context, req *livekit.UpdateParticipantRequest) (*livekit.ParticipantInfo, error) {
	f.updateCalls++
	f.updateReq = req
	f.updateDeadline, f.updateHasDeadline = ctx.Deadline()
	if err := f.blockIf(ctx, "update"); err != nil {
		return nil, err
	}
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return &livekit.ParticipantInfo{}, nil
}

func (f *fakeRoomServiceClient) RemoveParticipant(ctx context.Context, req *livekit.RoomParticipantIdentity) (*livekit.RemoveParticipantResponse, error) {
	f.removeCalls++
	f.removeReq = req
	f.removeDeadline, f.removeHasDeadline = ctx.Deadline()
	if err := f.blockIf(ctx, "remove"); err != nil {
		return nil, err
	}
	if f.removeErr != nil {
		return nil, f.removeErr
	}
	return &livekit.RemoveParticipantResponse{}, nil
}

// *lksdk.RoomServiceClient and the fake must stay interchangeable.
var (
	_ roomServiceClient = (*lksdk.RoomServiceClient)(nil)
	_ roomServiceClient = (*fakeRoomServiceClient)(nil)
)

// participantWithAudio builds a participant carrying a microphone track
// (sid "TR_mic"), so MuteParticipantTrack finds a target.
func participantWithAudio(identity string) *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{
		Identity: identity,
		Tracks: []*livekit.TrackInfo{
			{Sid: "TR_cam", Source: livekit.TrackSource_CAMERA},
			{Sid: "TR_mic", Source: livekit.TrackSource_MICROPHONE},
		},
	}
}

func TestNewRoomServiceClientUsesDefaultCallTimeout(t *testing.T) {
	client := NewRoomServiceClient(testLiveKitURL, testAPIKey, testAPISecret)

	if client == nil {
		t.Fatal("NewRoomServiceClient returned nil")
	}
	if client.client == nil {
		t.Fatal("NewRoomServiceClient left the room service client unset")
	}
	if client.timeout != DefaultCallTimeout {
		t.Errorf("timeout = %v, want %v", client.timeout, DefaultCallTimeout)
	}
}

func TestMuteParticipantTrackSendsMuteForMicrophoneTrack(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{
				{Sid: "PA_other", Identity: "someone-else"},
				participantWithAudio("p1"),
			},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	if err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true); err != nil {
		t.Fatalf("MuteParticipantTrack: %v", err)
	}
	if fake.listCalls != 1 {
		t.Errorf("ListParticipants called %d times, want 1", fake.listCalls)
	}
	if fake.listReq == nil {
		t.Fatal("ListParticipants received a nil request")
	}
	if fake.listReq.Room != "room-42" {
		t.Errorf("ListParticipants.Room = %q, want %q", fake.listReq.Room, "room-42")
	}
	if fake.muteCalls != 1 {
		t.Errorf("MutePublishedTrack called %d times, want 1", fake.muteCalls)
	}
	if fake.muteReq == nil {
		t.Fatal("MutePublishedTrack received a nil request")
	}
	if fake.muteReq.Room != "room-42" {
		t.Errorf("MutePublishedTrack.Room = %q, want %q", fake.muteReq.Room, "room-42")
	}
	if fake.muteReq.Identity != "p1" {
		t.Errorf("MutePublishedTrack.Identity = %q, want %q", fake.muteReq.Identity, "p1")
	}
	if fake.muteReq.TrackSid != "TR_mic" {
		t.Errorf("MutePublishedTrack.TrackSid = %q, want %q", fake.muteReq.TrackSid, "TR_mic")
	}
	if !fake.muteReq.Muted {
		t.Error("MutePublishedTrack.Muted = false, want true")
	}
}

func TestMuteParticipantTrackMissingParticipant(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{participantWithAudio("someone-else")},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
	if err == nil {
		t.Fatal("MuteParticipantTrack returned nil error, want participant-not-found")
	}
	if !strings.Contains(err.Error(), "participant p1 not found in room room-42") {
		t.Errorf("error %q lacks the participant-not-found context", err.Error())
	}
	if fake.muteCalls != 0 {
		t.Errorf("MutePublishedTrack called %d times, want 0", fake.muteCalls)
	}
}

func TestMuteParticipantTrackMissingMicrophoneTrack(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{{
				Identity: "p1",
				Tracks: []*livekit.TrackInfo{
					{Sid: "TR_cam", Source: livekit.TrackSource_CAMERA},
				},
			}},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
	if err != nil {
		t.Fatalf("missing microphone must not block metadata moderation: %v", err)
	}
	if fake.muteCalls != 0 {
		t.Errorf("MutePublishedTrack called %d times, want 0", fake.muteCalls)
	}
}

func TestMuteParticipantTrackPropagatesClientErrors(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		boom := errors.New("room service unavailable")
		fake := &fakeRoomServiceClient{listErr: boom}
		client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

		err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap %v", err, boom)
		}
		if !strings.Contains(err.Error(), "list participants in room room-42") {
			t.Errorf("error %q lacks the list context", err.Error())
		}
	})

	t.Run("mute", func(t *testing.T) {
		boom := errors.New("track gone")
		fake := &fakeRoomServiceClient{
			participantsResp: &livekit.ListParticipantsResponse{
				Participants: []*livekit.ParticipantInfo{participantWithAudio("p1")},
			},
			muteErr: boom,
		}
		client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

		err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap %v", err, boom)
		}
		if !strings.Contains(err.Error(), "mute track TR_mic for participant p1") {
			t.Errorf("error %q lacks the mute context", err.Error())
		}
	})
}

func TestMuteParticipantTrackTimesOutOnHungList(t *testing.T) {
	fake := &fakeRoomServiceClient{blockOn: "list"}
	client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

	start := time.Now()
	err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("MuteParticipantTrack returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "list participants in room room-42") {
		t.Errorf("error %q lacks the %q context", err.Error(), "list participants in room room-42")
	}
	if elapsed > 2*time.Second {
		t.Errorf("MuteParticipantTrack took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestMuteParticipantTrackTimesOutOnHungMute(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{participantWithAudio("p1")},
		},
		blockOn: "mute",
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

	start := time.Now()
	err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("MuteParticipantTrack returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "mute track TR_mic for participant p1") {
		t.Errorf("error %q lacks the %q context", err.Error(), "mute track TR_mic for participant p1")
	}
	if elapsed > 2*time.Second {
		t.Errorf("MuteParticipantTrack took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestUpdateParticipantMetadataSendsRequest(t *testing.T) {
	fake := &fakeRoomServiceClient{}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	metadata := `{"muted_by_owner":true}`
	if err := client.UpdateParticipantMetadata(context.Background(), "room-42", "p1", metadata); err != nil {
		t.Fatalf("UpdateParticipantMetadata: %v", err)
	}
	if fake.updateCalls != 1 {
		t.Errorf("UpdateParticipant called %d times, want 1", fake.updateCalls)
	}
	if fake.updateReq == nil {
		t.Fatal("UpdateParticipant received a nil request")
	}
	if fake.updateReq.Room != "room-42" {
		t.Errorf("UpdateParticipant.Room = %q, want %q", fake.updateReq.Room, "room-42")
	}
	if fake.updateReq.Identity != "p1" {
		t.Errorf("UpdateParticipant.Identity = %q, want %q", fake.updateReq.Identity, "p1")
	}
	if fake.updateReq.Metadata != metadata {
		t.Errorf("UpdateParticipant.Metadata = %q, want %q", fake.updateReq.Metadata, metadata)
	}
}

func TestUpdateParticipantMetadataPropagatesClientError(t *testing.T) {
	boom := errors.New("participant not found")
	fake := &fakeRoomServiceClient{updateErr: boom}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	err := client.UpdateParticipantMetadata(context.Background(), "room-42", "p1", `{"muted_by_owner":true}`)
	if !errors.Is(err, boom) {
		t.Errorf("error %v does not wrap %v", err, boom)
	}
	if !strings.Contains(err.Error(), "update metadata for participant p1 in room room-42") {
		t.Errorf("error %q lacks the %q context", err.Error(), "update metadata for participant p1 in room room-42")
	}
}

func TestUpdateParticipantMetadataTimesOutOnHungClient(t *testing.T) {
	fake := &fakeRoomServiceClient{blockOn: "update"}
	client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

	start := time.Now()
	err := client.UpdateParticipantMetadata(context.Background(), "room-42", "p1", `{"muted_by_owner":true}`)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("UpdateParticipantMetadata returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "update metadata for participant p1 in room room-42") {
		t.Errorf("error %q lacks the %q context", err.Error(), "update metadata for participant p1 in room room-42")
	}
	if elapsed > 2*time.Second {
		t.Errorf("UpdateParticipantMetadata took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestMuteParticipantTrackAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{participantWithAudio("p1")},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	before := time.Now()
	if err := client.MuteParticipantTrack(context.Background(), "room-42", "p1", true); err != nil {
		t.Fatalf("MuteParticipantTrack: %v", err)
	}

	assertDefaultDeadline(t, before, fake.listHasDeadline, fake.listDeadline, "ListParticipants")
	assertDefaultDeadline(t, before, fake.muteHasDeadline, fake.muteDeadline, "MutePublishedTrack")
}

func TestUpdateParticipantMetadataAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeRoomServiceClient{}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	before := time.Now()
	if err := client.UpdateParticipantMetadata(context.Background(), "room-42", "p1", `{"muted_by_owner":true}`); err != nil {
		t.Fatalf("UpdateParticipantMetadata: %v", err)
	}

	assertDefaultDeadline(t, before, fake.updateHasDeadline, fake.updateDeadline, "UpdateParticipant")
}

func TestListRoomsSendsRequest(t *testing.T) {
	fake := &fakeRoomServiceClient{}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	if err := client.ListRooms(context.Background()); err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	if fake.listRoomsCalls != 1 {
		t.Errorf("ListRooms called %d times, want 1", fake.listRoomsCalls)
	}
	if fake.listRoomsReq == nil {
		t.Fatal("ListRooms received a nil request")
	}
	if len(fake.listRoomsReq.Names) != 0 {
		t.Errorf("ListRooms.Names = %v, want no room-name filter (probe lists everything)", fake.listRoomsReq.Names)
	}
}

func TestListRoomsPropagatesClientError(t *testing.T) {
	boom := errors.New("room service unavailable")
	fake := &fakeRoomServiceClient{listRoomsErr: boom}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	err := client.ListRooms(context.Background())
	if !errors.Is(err, boom) {
		t.Errorf("error %v does not wrap %v", err, boom)
	}
	if !strings.Contains(err.Error(), "list rooms") {
		t.Errorf("error %q lacks the %q context", err.Error(), "list rooms")
	}
}

func TestListRoomsTimesOutOnHungClient(t *testing.T) {
	fake := &fakeRoomServiceClient{blockOn: "listRooms"}
	client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

	start := time.Now()
	err := client.ListRooms(context.Background())
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("ListRooms returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "list rooms") {
		t.Errorf("error %q lacks the %q context", err.Error(), "list rooms")
	}
	if elapsed > 2*time.Second {
		t.Errorf("ListRooms took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestListRoomsAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeRoomServiceClient{}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	before := time.Now()
	if err := client.ListRooms(context.Background()); err != nil {
		t.Fatalf("ListRooms: %v", err)
	}

	assertDefaultDeadline(t, before, fake.listRoomsHasDeadline, fake.listRoomsDeadline, "ListRooms")
}

func TestRemoveParticipantSendsRemovalForPresentParticipant(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{
				{Sid: "PA_other", Identity: "someone-else"},
				{Sid: "PA_p1", Identity: "p1"},
			},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	if err := client.RemoveParticipant(context.Background(), "room-42", "p1"); err != nil {
		t.Fatalf("RemoveParticipant: %v", err)
	}
	if fake.listCalls != 1 {
		t.Errorf("ListParticipants called %d times, want 1", fake.listCalls)
	}
	if fake.listReq == nil || fake.listReq.Room != "room-42" {
		t.Fatalf("ListParticipants must probe room room-42, got %+v", fake.listReq)
	}
	if fake.removeCalls != 1 {
		t.Errorf("RemoveParticipant called %d times, want 1", fake.removeCalls)
	}
	if fake.removeReq == nil {
		t.Fatal("RemoveParticipant received a nil request")
	}
	if fake.removeReq.Room != "room-42" {
		t.Errorf("RemoveParticipant.Room = %q, want %q", fake.removeReq.Room, "room-42")
	}
	if fake.removeReq.Identity != "p1" {
		t.Errorf("RemoveParticipant.Identity = %q, want %q", fake.removeReq.Identity, "p1")
	}
}

// A participant LiveKit no longer knows about is a nil error — removal is
// idempotent so the room-close flow can call it for every DB-active
// participant without distinguishing "already disconnected".
func TestRemoveParticipantMissingParticipantIsNil(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{{Sid: "PA_other", Identity: "someone-else"}},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	if err := client.RemoveParticipant(context.Background(), "room-42", "p1"); err != nil {
		t.Fatalf("RemoveParticipant of a missing participant must be nil, got %v", err)
	}
	if fake.removeCalls != 0 {
		t.Errorf("RemoveParticipant called %d times, want 0 (no RPC for a missing participant)", fake.removeCalls)
	}
}

func TestRemoveParticipantPropagatesClientErrors(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		boom := errors.New("room service unavailable")
		fake := &fakeRoomServiceClient{listErr: boom}
		client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

		err := client.RemoveParticipant(context.Background(), "room-42", "p1")
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap %v", err, boom)
		}
		if !strings.Contains(err.Error(), "list participants in room room-42") {
			t.Errorf("error %q lacks the list context", err.Error())
		}
	})

	t.Run("remove", func(t *testing.T) {
		boom := errors.New("removal rejected")
		fake := &fakeRoomServiceClient{
			participantsResp: &livekit.ListParticipantsResponse{
				Participants: []*livekit.ParticipantInfo{{Sid: "PA_p1", Identity: "p1"}},
			},
			removeErr: boom,
		}
		client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

		err := client.RemoveParticipant(context.Background(), "room-42", "p1")
		if !errors.Is(err, boom) {
			t.Errorf("error %v does not wrap %v", err, boom)
		}
		if !strings.Contains(err.Error(), "remove participant p1 from room room-42") {
			t.Errorf("error %q lacks the remove context", err.Error())
		}
	})
}

func TestRemoveParticipantTimesOutOnHungClient(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		fake := &fakeRoomServiceClient{blockOn: "list"}
		client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

		start := time.Now()
		err := client.RemoveParticipant(context.Background(), "room-42", "p1")
		elapsed := time.Since(start)

		if err == nil {
			t.Fatal("RemoveParticipant returned nil error, want deadline exceeded")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
		}
		if !strings.Contains(err.Error(), "list participants in room room-42") {
			t.Errorf("error %q lacks the %q context", err.Error(), "list participants in room room-42")
		}
		if elapsed > 2*time.Second {
			t.Errorf("RemoveParticipant took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
		}
	})

	t.Run("remove", func(t *testing.T) {
		fake := &fakeRoomServiceClient{
			participantsResp: &livekit.ListParticipantsResponse{
				Participants: []*livekit.ParticipantInfo{{Sid: "PA_p1", Identity: "p1"}},
			},
			blockOn: "remove",
		}
		client := newRoomServiceClientWithClientAndTimeout(fake, testShortCallTimeout)

		start := time.Now()
		err := client.RemoveParticipant(context.Background(), "room-42", "p1")
		elapsed := time.Since(start)

		if err == nil {
			t.Fatal("RemoveParticipant returned nil error, want deadline exceeded")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
		}
		if !strings.Contains(err.Error(), "remove participant p1 from room room-42") {
			t.Errorf("error %q lacks the %q context", err.Error(), "remove participant p1 from room room-42")
		}
		if elapsed > 2*time.Second {
			t.Errorf("RemoveParticipant took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
		}
	})
}

func TestRemoveParticipantAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeRoomServiceClient{
		participantsResp: &livekit.ListParticipantsResponse{
			Participants: []*livekit.ParticipantInfo{{Sid: "PA_p1", Identity: "p1"}},
		},
	}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)

	before := time.Now()
	if err := client.RemoveParticipant(context.Background(), "room-42", "p1"); err != nil {
		t.Fatalf("RemoveParticipant: %v", err)
	}

	assertDefaultDeadline(t, before, fake.listHasDeadline, fake.listDeadline, "ListParticipants")
	assertDefaultDeadline(t, before, fake.removeHasDeadline, fake.removeDeadline, "RemoveParticipant")
}

func TestLiftRestrictionDoesNotOpenMicrophone(t *testing.T) {
	fake := &fakeRoomServiceClient{participantsResp: &livekit.ListParticipantsResponse{
		Participants: []*livekit.ParticipantInfo{participantWithAudio("p1")},
	}}
	client := newRoomServiceClientWithClientAndTimeout(fake, DefaultCallTimeout)
	if err := client.MuteParticipantTrack(t.Context(), "room", "p1", false); err != nil {
		t.Fatal(err)
	}
	if fake.muteCalls != 0 {
		t.Fatal("lifting a restriction must leave the local mic alone")
	}
}
