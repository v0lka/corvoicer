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
	ListParticipants(ctx context.Context, req *livekit.ListParticipantsRequest) (*livekit.ListParticipantsResponse, error)
	MutePublishedTrack(ctx context.Context, req *livekit.MuteRoomTrackRequest) (*livekit.MuteRoomTrackResponse, error)
	UpdateParticipant(ctx context.Context, req *livekit.UpdateParticipantRequest) (*livekit.ParticipantInfo, error)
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

	if audioTrackID == "" {
		return fmt.Errorf("no microphone track found for participant %s", identity)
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
