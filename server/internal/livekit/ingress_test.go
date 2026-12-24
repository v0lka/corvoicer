package livekit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/livekit/protocol/livekit"
)

// fakeIngressClient records the requests IngressService sends so tests can
// assert the request shape and the error mapping without network access.
type fakeIngressClient struct {
	createReq  *livekit.CreateIngressRequest
	createInfo *livekit.IngressInfo
	createErr  error

	deleteReq *livekit.DeleteIngressRequest
	deleteErr error

	createCalls int
	deleteCalls int
}

func (f *fakeIngressClient) CreateIngress(_ context.Context, req *livekit.CreateIngressRequest) (*livekit.IngressInfo, error) {
	f.createCalls++
	f.createReq = req
	if f.createErr != nil {
		return nil, f.createErr
	}
	return f.createInfo, nil
}

func (f *fakeIngressClient) DeleteIngress(_ context.Context, req *livekit.DeleteIngressRequest) (*livekit.IngressInfo, error) {
	f.deleteCalls++
	f.deleteReq = req
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return &livekit.IngressInfo{}, nil
}

// *lksdk.IngressClient and the fake must stay interchangeable.
var _ ingressClient = (*fakeIngressClient)(nil)

func TestNewIngressServiceWiresClient(t *testing.T) {
	svc := NewIngressService(testLiveKitURL, testAPIKey, testAPISecret)

	if svc == nil {
		t.Fatal("NewIngressService returned nil")
	}
	if svc.client == nil {
		t.Fatal("NewIngressService left the ingress client unset")
	}
}

func TestCreateWHIPIngressBuildsResult(t *testing.T) {
	fake := &fakeIngressClient{
		createInfo: &livekit.IngressInfo{
			IngressId: "IN_123",
			StreamKey: "sk_abc",
			Url:       "https://whip.example.com/w/IN_123",
		},
	}
	svc := newIngressServiceWithClient(fake)

	result, err := svc.CreateWHIPIngress(context.Background(), "room-42")
	if err != nil {
		t.Fatalf("CreateWHIPIngress: %v", err)
	}
	if fake.createCalls != 1 {
		t.Errorf("CreateIngress called %d times, want 1", fake.createCalls)
	}

	if result.IngressID != "IN_123" {
		t.Errorf("IngressID = %q, want %q", result.IngressID, "IN_123")
	}
	if result.StreamKey != "sk_abc" {
		t.Errorf("StreamKey = %q, want %q", result.StreamKey, "sk_abc")
	}
	if result.URL != "https://whip.example.com/w/IN_123" {
		t.Errorf("URL = %q, want %q", result.URL, "https://whip.example.com/w/IN_123")
	}
	if result.ParticipantIdentity != "stream:room-42" {
		t.Errorf("ParticipantIdentity = %q, want %q", result.ParticipantIdentity, "stream:room-42")
	}
}

func TestCreateWHIPIngressBuildsRequest(t *testing.T) {
	fake := &fakeIngressClient{createInfo: &livekit.IngressInfo{IngressId: "IN_1"}}
	svc := newIngressServiceWithClient(fake)

	if _, err := svc.CreateWHIPIngress(context.Background(), "room-42"); err != nil {
		t.Fatalf("CreateWHIPIngress: %v", err)
	}

	req := fake.createReq
	if req == nil {
		t.Fatal("CreateIngress received a nil request")
	}
	if req.InputType != livekit.IngressInput_WHIP_INPUT {
		t.Errorf("InputType = %v, want %v", req.InputType, livekit.IngressInput_WHIP_INPUT)
	}
	if req.Name != "stream-room-42" {
		t.Errorf("Name = %q, want %q", req.Name, "stream-room-42")
	}
	if req.RoomName != "room-42" {
		t.Errorf("RoomName = %q, want %q", req.RoomName, "room-42")
	}
	if req.ParticipantIdentity != "stream:room-42" {
		t.Errorf("ParticipantIdentity = %q, want %q", req.ParticipantIdentity, "stream:room-42")
	}
	if req.ParticipantName != "Stream" {
		t.Errorf("ParticipantName = %q, want %q", req.ParticipantName, "Stream")
	}
	if !req.BypassTranscoding {
		t.Error("BypassTranscoding = false, want true")
	}
}

func TestCreateWHIPIngressPropagatesClientError(t *testing.T) {
	boom := errors.New("ingress service unavailable")
	fake := &fakeIngressClient{createErr: boom}
	svc := newIngressServiceWithClient(fake)

	result, err := svc.CreateWHIPIngress(context.Background(), "room-42")
	if err == nil {
		t.Fatal("CreateWHIPIngress returned nil error, want client error")
	}
	if !errors.Is(err, boom) {
		t.Errorf("error %v does not wrap client error %v", err, boom)
	}
	if !strings.Contains(err.Error(), "create WHIP ingress") {
		t.Errorf("error %q lacks the %q context", err.Error(), "create WHIP ingress")
	}
	if result != nil {
		t.Errorf("result = %+v, want nil on error", result)
	}
}

func TestDeleteIngressSendsIngressID(t *testing.T) {
	fake := &fakeIngressClient{}
	svc := newIngressServiceWithClient(fake)

	if err := svc.DeleteIngress(context.Background(), "IN_777"); err != nil {
		t.Fatalf("DeleteIngress: %v", err)
	}
	if fake.deleteCalls != 1 {
		t.Errorf("DeleteIngress called %d times, want 1", fake.deleteCalls)
	}
	if fake.deleteReq == nil {
		t.Fatal("DeleteIngress received a nil request")
	}
	if fake.deleteReq.IngressId != "IN_777" {
		t.Errorf("IngressId = %q, want %q", fake.deleteReq.IngressId, "IN_777")
	}
}

func TestDeleteIngressPropagatesClientError(t *testing.T) {
	boom := errors.New("not found")
	fake := &fakeIngressClient{deleteErr: boom}
	svc := newIngressServiceWithClient(fake)

	err := svc.DeleteIngress(context.Background(), "IN_777")
	if err == nil {
		t.Fatal("DeleteIngress returned nil error, want client error")
	}
	if !errors.Is(err, boom) {
		t.Errorf("error %v does not wrap client error %v", err, boom)
	}
	if !strings.Contains(err.Error(), "delete ingress IN_777") {
		t.Errorf("error %q lacks the %q context", err.Error(), "delete ingress IN_777")
	}
}
