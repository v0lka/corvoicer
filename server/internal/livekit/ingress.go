package livekit

import (
	"context"
	"fmt"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// ingressClient is the subset of *lksdk.IngressClient used by IngressService.
// It exists so unit tests can substitute a fake without network access.
type ingressClient interface {
	CreateIngress(ctx context.Context, req *livekit.CreateIngressRequest) (*livekit.IngressInfo, error)
	DeleteIngress(ctx context.Context, req *livekit.DeleteIngressRequest) (*livekit.IngressInfo, error)
}

type IngressService struct {
	client ingressClient
}

func NewIngressService(url, apiKey, apiSecret string) *IngressService {
	return newIngressServiceWithClient(lksdk.NewIngressClient(url, apiKey, apiSecret))
}

// newIngressServiceWithClient wires an IngressService to an arbitrary
// ingressClient; tests use it to inject a fake.
func newIngressServiceWithClient(client ingressClient) *IngressService {
	return &IngressService{client: client}
}

type IngressResult struct {
	IngressID           string
	StreamKey           string
	URL                 string
	ParticipantIdentity string
}

func (s *IngressService) CreateWHIPIngress(ctx context.Context, roomID string) (*IngressResult, error) {
	participantIdentity := "stream:" + roomID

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
	_, err := s.client.DeleteIngress(ctx, &livekit.DeleteIngressRequest{
		IngressId: ingressID,
	})
	if err != nil {
		return fmt.Errorf("delete ingress %s: %w", ingressID, err)
	}
	return nil
}
