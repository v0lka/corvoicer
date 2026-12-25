package livekit

import (
	"context"
	"fmt"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// DefaultCallTimeout bounds every outbound LiveKit SDK call. Each adapter
// derives the call context from the caller's context with this timeout, so a
// hung LiveKit API cannot pin an HTTP handler or the cleanup loop forever.
const DefaultCallTimeout = 10 * time.Second

// StreamIdentityPrefix prefixes the LiveKit participant identity of the stream
// ingress participant. The full identity is StreamIdentityPrefix + room ID.
const StreamIdentityPrefix = "stream:"

// ingressClient is the subset of *lksdk.IngressClient used by IngressService.
// It exists so unit tests can substitute a fake without network access.
type ingressClient interface {
	CreateIngress(ctx context.Context, req *livekit.CreateIngressRequest) (*livekit.IngressInfo, error)
	DeleteIngress(ctx context.Context, req *livekit.DeleteIngressRequest) (*livekit.IngressInfo, error)
}

type IngressService struct {
	client  ingressClient
	timeout time.Duration
}

func NewIngressService(url, apiKey, apiSecret string) *IngressService {
	return newIngressServiceWithTimeout(lksdk.NewIngressClient(url, apiKey, apiSecret), DefaultCallTimeout)
}

// newIngressServiceWithClient wires an IngressService to an arbitrary
// ingressClient with DefaultCallTimeout; tests use it to inject a fake.
func newIngressServiceWithClient(client ingressClient) *IngressService {
	return newIngressServiceWithTimeout(client, DefaultCallTimeout)
}

// newIngressServiceWithTimeout wires an IngressService to an arbitrary
// ingressClient and call timeout; tests use it to inject a fake and a short
// timeout.
func newIngressServiceWithTimeout(client ingressClient, timeout time.Duration) *IngressService {
	return &IngressService{client: client, timeout: timeout}
}

type IngressResult struct {
	IngressID           string
	StreamKey           string
	URL                 string
	ParticipantIdentity string
}

func (s *IngressService) CreateWHIPIngress(ctx context.Context, roomID string) (*IngressResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	participantIdentity := StreamIdentityPrefix + roomID

	req := &livekit.CreateIngressRequest{
		InputType:           livekit.IngressInput_WHIP_INPUT,
		Name:                "stream-" + roomID,
		RoomName:            roomID,
		ParticipantIdentity: participantIdentity,
		ParticipantName:     "Stream",
		BypassTranscoding:   true,
	}

	info, err := s.client.CreateIngress(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("create WHIP ingress: %w", err)
	}

	return &IngressResult{
		IngressID:           info.IngressId,
		StreamKey:           info.StreamKey,
		URL:                 info.Url,
		ParticipantIdentity: participantIdentity,
	}, nil
}

func (s *IngressService) DeleteIngress(ctx context.Context, ingressID string) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	_, err := s.client.DeleteIngress(ctx, &livekit.DeleteIngressRequest{
		IngressId: ingressID,
	})
	if err != nil {
		return fmt.Errorf("delete ingress %s: %w", ingressID, err)
	}
	return nil
}
