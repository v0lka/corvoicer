package livekit

import (
	"context"
	"fmt"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// roomServiceClient is the subset of *lksdk.RoomServiceClient used by
// RoomServiceClient. It exists so unit tests can substitute a fake without
// network access.
type roomServiceClient interface {
	ListRooms(ctx context.Context, req *livekit.ListRoomsRequest) (*livekit.ListRoomsResponse, error)
	ListParticipants(ctx context.Context, req *livekit.ListParticipantsRequest) (*livekit.ListParticipantsResponse, error)
	MutePublishedTrack(ctx context.Context, req *livekit.MuteRoomTrackRequest) (*livekit.MuteRoomTrackResponse, error)
	UpdateParticipant(ctx context.Context, req *livekit.UpdateParticipantRequest) (*livekit.ParticipantInfo, error)
	RemoveParticipant(ctx context.Context, req *livekit.RoomParticipantIdentity) (*livekit.RemoveParticipantResponse, error)
}

type RoomServiceClient struct {
	client  roomServiceClient
	timeout time.Duration
}

func NewRoomServiceClient(url, apiKey, apiSecret string) *RoomServiceClient {
	return newRoomServiceClientWithClientAndTimeout(lksdk.NewRoomServiceClient(url, apiKey, apiSecret), DefaultCallTimeout)
}

// newRoomServiceClientWithClientAndTimeout wires a RoomServiceClient to an
// arbitrary roomServiceClient and call timeout; tests use it to inject a fake
// and a short timeout.
func newRoomServiceClientWithClientAndTimeout(client roomServiceClient, timeout time.Duration) *RoomServiceClient {
	return &RoomServiceClient{client: client, timeout: timeout}
}

func (c *RoomServiceClient) MuteParticipantTrack(ctx context.Context, roomName, identity string, muted bool) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	participants, err := c.client.ListParticipants(ctx, &livekit.ListParticipantsRequest{
		Room: roomName,
	})
	if err != nil {
		return fmt.Errorf("list participants in room %s: %w", roomName, err)
	}

	var targetParticipant *livekit.ParticipantInfo
	for _, p := range participants.Participants {
		if p.Identity == identity {
			targetParticipant = p
			break
		}
	}

	if targetParticipant == nil {
		return fmt.Errorf("participant %s not found in room %s", identity, roomName)
	}

	var audioTrackID string
	for _, track := range targetParticipant.Tracks {
		if track.Source == livekit.TrackSource_MICROPHONE {
			audioTrackID = track.Sid
			break
		}
	}

	// Removing an owner restriction never opens the participant's mic.
	if !muted || audioTrackID == "" {
		// A text-only participant can still request speech. Keep applying
		// the owner restriction through participant metadata.
		return nil
	}

	_, err = c.client.MutePublishedTrack(ctx, &livekit.MuteRoomTrackRequest{
		Room:     roomName,
		Identity: identity,
		TrackSid: audioTrackID,
		Muted:    muted,
	})
	if err != nil {
		return fmt.Errorf("mute track %s for participant %s: %w", audioTrackID, identity, err)
	}

	return nil
}

func (c *RoomServiceClient) UpdateParticipantMetadata(ctx context.Context, roomName, identity string, metadata string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	_, err := c.client.UpdateParticipant(ctx, &livekit.UpdateParticipantRequest{
		Room:     roomName,
		Identity: identity,
		Metadata: metadata,
	})
	if err != nil {
		return fmt.Errorf("update metadata for participant %s in room %s: %w", identity, roomName, err)
	}
	return nil
}

// ListRooms probes the LiveKit Server API: it asks for the (unfiltered, so
// possibly empty) room list and reports only whether the call succeeded. The
// readiness endpoint (main.healthReady) uses it as the LiveKit availability
// check; no caller needs the room payload itself.
func (c *RoomServiceClient) ListRooms(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	if _, err := c.client.ListRooms(ctx, &livekit.ListRoomsRequest{}); err != nil {
		return fmt.Errorf("list rooms: %w", err)
	}
	return nil
}

// RemoveParticipant disconnects a participant from a LiveKit room. The
// participant is looked up first with ListParticipants: a participant who is
// already gone is a nil error (removal is idempotent — the room-close flow
// calls this for every DB-active participant, including ones LiveKit already
// dropped), and only a present participant triggers the removal RPC under
// the default call timeout.
func (c *RoomServiceClient) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	participants, err := c.client.ListParticipants(ctx, &livekit.ListParticipantsRequest{
		Room: roomName,
	})
	if err != nil {
		return fmt.Errorf("list participants in room %s: %w", roomName, err)
	}

	var targetParticipant *livekit.ParticipantInfo
	for _, p := range participants.Participants {
		if p.Identity == identity {
			targetParticipant = p
			break
		}
	}

	if targetParticipant == nil {
		return nil
	}

	_, err = c.client.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	if err != nil {
		return fmt.Errorf("remove participant %s from room %s: %w", identity, roomName, err)
	}
	return nil
}
