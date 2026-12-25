package metrics

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fakeStatsSource is a StatsSource double with per-counter values and
// injectable errors, counting calls for the collector tests.
type fakeStatsSource struct {
	mu           sync.Mutex
	calls        int
	rooms        int
	participants int
	streams      int
	errRooms     error
	errParts     error
	errStreams   error
}

func (f *fakeStatsSource) CountActiveRooms(ctx context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.rooms, f.errRooms
}

func (f *fakeStatsSource) CountActiveParticipants(ctx context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.participants, f.errParts
}

func (f *fakeStatsSource) CountActiveStreams(ctx context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.streams, f.errStreams
}

func (f *fakeStatsSource) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestUpdateGaugesSetsValuesFromSource(t *testing.T) {
	src := &fakeStatsSource{rooms: 3, participants: 7, streams: 2}

	UpdateGauges(context.Background(), src)

	if got := testutil.ToFloat64(activeRooms); got != 3 {
		t.Errorf("active rooms gauge = %v, want 3", got)
	}
	if got := testutil.ToFloat64(activeParticipants); got != 7 {
		t.Errorf("active participants gauge = %v, want 7", got)
	}
	if got := testutil.ToFloat64(activeStreams); got != 2 {
		t.Errorf("active streams gauge = %v, want 2", got)
	}
}

func TestUpdateGaugesKeepsPreviousValueOnError(t *testing.T) {
	UpdateGauges(context.Background(), &fakeStatsSource{rooms: 5, participants: 6, streams: 7})

	// Every count fails: gauges must keep their previous values.
	boom := errors.New("count failed")
	UpdateGauges(context.Background(), &fakeStatsSource{errRooms: boom, errParts: boom, errStreams: boom})

	if got := testutil.ToFloat64(activeRooms); got != 5 {
		t.Errorf("active rooms gauge = %v, want unchanged 5", got)
	}
	if got := testutil.ToFloat64(activeParticipants); got != 6 {
		t.Errorf("active participants gauge = %v, want unchanged 6", got)
	}
	if got := testutil.ToFloat64(activeStreams); got != 7 {
		t.Errorf("active streams gauge = %v, want unchanged 7", got)
	}
}

func TestStartGaugeCollectorRefreshesImmediatelyAndPeriodically(t *testing.T) {
	src := &fakeStatsSource{rooms: 42, participants: 42, streams: 42}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go StartGaugeCollector(ctx, src, 5*time.Millisecond)

	// The immediate refresh plus at least one tick must land quickly.
	deadline := time.Now().Add(2 * time.Second)
	for src.callCount() < 6 { // two full refreshes = 6 calls
		if time.Now().After(deadline) {
			t.Fatalf("collector only performed %d calls, want >= 6", src.callCount())
		}
		time.Sleep(2 * time.Millisecond)
	}

	if got := testutil.ToFloat64(activeRooms); got != 42 {
		t.Errorf("active rooms gauge = %v, want 42", got)
	}
}

func TestWebhookAndCleanupCountersIncrement(t *testing.T) {
	beforeEvents := testutil.ToFloat64(webhookEvents.WithLabelValues("ingress_ended"))
	beforeVerify := testutil.ToFloat64(webhookErrors.WithLabelValues("verify"))
	beforeHandle := testutil.ToFloat64(webhookErrors.WithLabelValues("handle"))
	beforeDeletedRooms := testutil.ToFloat64(cleanupDeleted.WithLabelValues("rooms"))
	beforeDeletedMessages := testutil.ToFloat64(cleanupDeleted.WithLabelValues("messages"))
	beforeCleanupErr := testutil.ToFloat64(cleanupErrors.WithLabelValues("messages"))

	IncWebhookEvent("ingress_ended")
	IncWebhookError("verify")
	IncWebhookError("handle")
	AddCleanupDeleted("rooms", 7)
	AddCleanupDeleted("messages", 0)
	IncCleanupError("messages")

	if got := testutil.ToFloat64(webhookEvents.WithLabelValues("ingress_ended")) - beforeEvents; got != 1 {
		t.Errorf("webhook events (ingress_ended) delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(webhookErrors.WithLabelValues("verify")) - beforeVerify; got != 1 {
		t.Errorf("webhook errors (verify) delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(webhookErrors.WithLabelValues("handle")) - beforeHandle; got != 1 {
		t.Errorf("webhook errors (handle) delta = %v, want 1", got)
	}
	if got := testutil.ToFloat64(cleanupDeleted.WithLabelValues("rooms")) - beforeDeletedRooms; got != 7 {
		t.Errorf("cleanup deleted (rooms) delta = %v, want 7", got)
	}
	if got := testutil.ToFloat64(cleanupDeleted.WithLabelValues("messages")) - beforeDeletedMessages; got != 0 {
		t.Errorf("cleanup deleted (messages) delta = %v, want 0", got)
	}
	if got := testutil.ToFloat64(cleanupErrors.WithLabelValues("messages")) - beforeCleanupErr; got != 1 {
		t.Errorf("cleanup errors (messages) delta = %v, want 1", got)
	}
}
