package livekit

import (
	"context"
	"errors"
	"github.com/twitchtv/twirp"
	"strings"
	"testing"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// fakeIngressClient records the requests IngressService sends so tests can
// assert the request shape, the error mapping and the call deadline without
// network access. With block set, every call waits for the context to end and
// returns its error, modelling a hung LiveKit API.
type fakeIngressClient struct {
	list       *livekit.ListIngressResponse
	listErr    error
	createReq  *livekit.CreateIngressRequest
	createInfo *livekit.IngressInfo
	createErr  error

	deleteReq *livekit.DeleteIngressRequest
	deleteErr error

	block bool

	createCalls       int
	createDeadline    time.Time
	createHasDeadline bool
	deleteCalls       int
	deleteDeadline    time.Time
	deleteHasDeadline bool
}

func (f *fakeIngressClient) ListIngress(context.Context, *livekit.ListIngressRequest) (*livekit.ListIngressResponse, error) {
	return f.list, f.listErr
}
func (f *fakeIngressClient) CreateIngress(ctx context.Context, req *livekit.CreateIngressRequest) (*livekit.IngressInfo, error) {
	f.createCalls++
	f.createReq = req
	f.createDeadline, f.createHasDeadline = ctx.Deadline()
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	return f.createInfo, nil
}

func (f *fakeIngressClient) DeleteIngress(ctx context.Context, req *livekit.DeleteIngressRequest) (*livekit.IngressInfo, error) {
	f.deleteCalls++
	f.deleteReq = req
	f.deleteDeadline, f.deleteHasDeadline = ctx.Deadline()
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return &livekit.IngressInfo{}, nil
}

// *lksdk.IngressClient and the fake must stay interchangeable.
var (
	_ ingressClient = (*lksdk.IngressClient)(nil)
	_ ingressClient = (*fakeIngressClient)(nil)
)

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
	wantIdentity := StreamIdentityPrefix + "room-42"
	if result.ParticipantIdentity != wantIdentity {
		t.Errorf("ParticipantIdentity = %q, want %q", result.ParticipantIdentity, wantIdentity)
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
	wantIdentity := StreamIdentityPrefix + "room-42"
	if req.ParticipantIdentity != wantIdentity {
		t.Errorf("ParticipantIdentity = %q, want %q", req.ParticipantIdentity, wantIdentity)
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

func TestDeleteIngressAlreadyRetired(t *testing.T) {
	svc := newIngressServiceWithClient(&fakeIngressClient{deleteErr: twirp.NotFoundError("gone")})
	if err := svc.DeleteIngress(t.Context(), "gone"); err != nil {
		t.Fatal(err)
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

// testShortCallTimeout keeps timeout tests fast while leaving room for a
// loaded CI machine to schedule the goroutine.
const testShortCallTimeout = 25 * time.Millisecond

// assertDefaultDeadline verifies that an adapter derived the call context with
// DefaultCallTimeout when the caller supplied none. before is the wall-clock
// instant captured just before the call.
func assertDefaultDeadline(t *testing.T, before time.Time, hasDeadline bool, deadline time.Time, call string) {
	t.Helper()

	if !hasDeadline {
		t.Fatalf("%s received a context without a deadline", call)
	}
	low := before.Add(DefaultCallTimeout - time.Second)
	high := before.Add(DefaultCallTimeout + time.Second)
	if deadline.Before(low) || deadline.After(high) {
		t.Errorf("%s deadline = %v, want ~%v after %v", call, deadline, DefaultCallTimeout, before)
	}
}

func TestNewIngressServiceUsesDefaultCallTimeout(t *testing.T) {
	svc := NewIngressService(testLiveKitURL, testAPIKey, testAPISecret)

	if svc.timeout != DefaultCallTimeout {
		t.Errorf("timeout = %v, want %v", svc.timeout, DefaultCallTimeout)
	}
}

func TestCreateWHIPIngressTimesOutOnHungClient(t *testing.T) {
	fake := &fakeIngressClient{block: true}
	svc := newIngressServiceWithTimeout(fake, testShortCallTimeout)

	start := time.Now()
	result, err := svc.CreateWHIPIngress(context.Background(), "room-42")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("CreateWHIPIngress returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "create WHIP ingress") {
		t.Errorf("error %q lacks the %q context", err.Error(), "create WHIP ingress")
	}
	if result != nil {
		t.Errorf("result = %+v, want nil on error", result)
	}
	if elapsed > 2*time.Second {
		t.Errorf("CreateWHIPIngress took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestDeleteIngressTimesOutOnHungClient(t *testing.T) {
	fake := &fakeIngressClient{block: true}
	svc := newIngressServiceWithTimeout(fake, testShortCallTimeout)

	start := time.Now()
	err := svc.DeleteIngress(context.Background(), "IN_777")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("DeleteIngress returned nil error, want deadline exceeded")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap %v", err, context.DeadlineExceeded)
	}
	if !strings.Contains(err.Error(), "delete ingress IN_777") {
		t.Errorf("error %q lacks the %q context", err.Error(), "delete ingress IN_777")
	}
	if elapsed > 2*time.Second {
		t.Errorf("DeleteIngress took %v, want it bounded by the %v timeout", elapsed, testShortCallTimeout)
	}
}

func TestCreateWHIPIngressAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeIngressClient{createInfo: &livekit.IngressInfo{IngressId: "IN_1"}}
	svc := newIngressServiceWithClient(fake)

	before := time.Now()
	if _, err := svc.CreateWHIPIngress(context.Background(), "room-42"); err != nil {
		t.Fatalf("CreateWHIPIngress: %v", err)
	}

	assertDefaultDeadline(t, before, fake.createHasDeadline, fake.createDeadline, "CreateIngress")
}

func TestDeleteIngressAppliesDefaultCallTimeout(t *testing.T) {
	fake := &fakeIngressClient{}
	svc := newIngressServiceWithClient(fake)

	before := time.Now()
	if err := svc.DeleteIngress(context.Background(), "IN_777"); err != nil {
		t.Fatalf("DeleteIngress: %v", err)
	}

	assertDefaultDeadline(t, before, fake.deleteHasDeadline, fake.deleteDeadline, "DeleteIngress")
}

func TestRetireRoomIngressScopedAndFailClosed(t *testing.T) {
	f := &fakeIngressClient{listErr: errors.New("offline")}
	svc := newIngressServiceWithClient(f)
	if svc.RetireRoomIngress(t.Context(), "a") == nil {
		t.Fatal("lookup failure treated as absence")
	}
	f.listErr = nil
	f.list = &livekit.ListIngressResponse{Items: []*livekit.IngressInfo{
		{IngressId: "other", RoomName: "b", Name: "stream-a", ParticipantIdentity: "stream:a", InputType: livekit.IngressInput_WHIP_INPUT},
		{IngressId: "unrelated", RoomName: "a", Name: "stream-a", ParticipantIdentity: "other", InputType: livekit.IngressInput_WHIP_INPUT},
		{IngressId: "expected", RoomName: "a", Name: "stream-a", ParticipantIdentity: "stream:a", InputType: livekit.IngressInput_WHIP_INPUT},
	}}
	if err := svc.RetireRoomIngress(t.Context(), "a"); err != nil || f.deleteCalls != 1 || f.deleteReq.IngressId != "expected" {
		t.Fatal("wrong recovery scope")
	}
	f.deleteErr = errors.New("offline")
	if svc.RetireRoomIngress(t.Context(), "a") == nil {
		t.Fatal("unconfirmed deletion")
	}
}
