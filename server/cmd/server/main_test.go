package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
)

// The readiness probe must keep working against the production types:
// *sql.DB is the dbPinger wired in main, *lk.RoomServiceClient is the
// lkChecker wired in main.
var (
	_ dbPinger  = (*sql.DB)(nil)
	_ lkChecker = (*lk.RoomServiceClient)(nil)
)

// fakeDBPinger stands in for the *sql.DB the readiness probe pings. With
// block set, PingContext waits for the context to end and returns its error,
// modelling a hung database.
type fakeDBPinger struct {
	err         error
	block       bool
	calls       int
	deadline    time.Time
	hasDeadline bool
}

func (f *fakeDBPinger) PingContext(ctx context.Context) error {
	f.calls++
	f.deadline, f.hasDeadline = ctx.Deadline()
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.err
}

// fakeLKChecker stands in for the *lk.RoomServiceClient the readiness probe
// calls. With block set, ListRooms waits for the context to end and returns
// its error, modelling a hung LiveKit API. A non-blocked call on an already
// expired context also fails, like a real gRPC call would.
type fakeLKChecker struct {
	err         error
	block       bool
	calls       int
	deadline    time.Time
	hasDeadline bool
}

func (f *fakeLKChecker) ListRooms(ctx context.Context) error {
	f.calls++
	f.deadline, f.hasDeadline = ctx.Deadline()
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.err
}

// callHealthReady exercises the handler with the given fakes and returns the
// recorder plus both fakes' post-state.
func callHealthReady(t *testing.T, db *fakeDBPinger, rooms *fakeLKChecker) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	rec := httptest.NewRecorder()
	healthReady(db, rooms).ServeHTTP(rec, req)
	return rec
}

func TestHealthReadyAllChecksPass(t *testing.T) {
	db := &fakeDBPinger{}
	rooms := &fakeLKChecker{}
	rec := callHealthReady(t, db, rooms)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	wantBody := `{"status":"ok","checks":{"database":"ok","livekit":"ok"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
	if db.calls != 1 {
		t.Errorf("PingContext called %d times, want 1", db.calls)
	}
	if rooms.calls != 1 {
		t.Errorf("ListRooms called %d times, want 1", rooms.calls)
	}
}

func TestHealthReadyRouteAlsoServesHead(t *testing.T) {
	// The route is registered in main as "GET /health/ready"; per
	// net/http a GET pattern also serves HEAD, so the probe's full cost
	// (SQLite ping + LiveKit ListRooms) is reachable with a one-word
	// verb change. That is why the readiness bucket in the rate limiter
	// is method-agnostic — see TestRateLimitReadinessBucketAppliesToEveryMethod
	// (middleware suite). This pins the routing premise behind it.
	db := &fakeDBPinger{}
	rooms := &fakeLKChecker{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/ready", healthReady(db, rooms))

	req := httptest.NewRequest(http.MethodHead, "/health/ready", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD /health/ready: status = %d, want %d (a GET pattern also serves HEAD)", rec.Code, http.StatusOK)
	}
	if db.calls != 1 || rooms.calls != 1 {
		t.Fatalf("HEAD probe ran %d db / %d livekit checks, want 1/1 (HEAD drives the full probe cost)", db.calls, rooms.calls)
	}
}

func TestHealthReadyDatabaseUnavailable(t *testing.T) {
	db := &fakeDBPinger{err: errors.New("driver: bad connection file is locked")}
	rooms := &fakeLKChecker{}
	rec := callHealthReady(t, db, rooms)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	wantBody := `{"status":"unavailable","checks":{"database":"unavailable","livekit":"ok"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
	if rooms.calls != 1 {
		t.Errorf("ListRooms called %d times, want 1: every check must run so the body reports all dependencies", rooms.calls)
	}
	if strings.Contains(rec.Body.String(), "driver") {
		t.Errorf("body %q leaks the database error detail; want per-check status only", rec.Body.String())
	}
}

func TestHealthReadyLiveKitUnavailable(t *testing.T) {
	db := &fakeDBPinger{}
	rooms := &fakeLKChecker{err: errors.New("rpc error: LiveKit server unreachable")}
	rec := callHealthReady(t, db, rooms)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	wantBody := `{"status":"unavailable","checks":{"database":"ok","livekit":"unavailable"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody {
		t.Errorf("body = %q, want %q", got, wantBody)
	}
	if db.calls != 1 {
		t.Errorf("PingContext called %d times, want 1", db.calls)
	}
	if strings.Contains(rec.Body.String(), "unreachable") {
		t.Errorf("body %q leaks the LiveKit error detail; want per-check status only", rec.Body.String())
	}
}

func TestHealthReadyBothUnavailable(t *testing.T) {
	db := &fakeDBPinger{err: errors.New("db down")}
	rooms := &fakeLKChecker{err: errors.New("livekit down")}
	rec := callHealthReady(t, db, rooms)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	var resp readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if resp.Status != "unavailable" {
		t.Errorf("status field = %q, want unavailable", resp.Status)
	}
	if resp.Checks.Database != "unavailable" || resp.Checks.LiveKit != "unavailable" {
		t.Errorf("checks = %+v, want both unavailable", resp.Checks)
	}
}

func TestHealthReadyAppliesTimeoutBudget(t *testing.T) {
	db := &fakeDBPinger{}
	rooms := &fakeLKChecker{}

	before := time.Now()
	callHealthReady(t, db, rooms)

	for _, c := range []struct {
		name       string
		has        bool
		deadline   time.Time
		checkCalls int
	}{
		{"PingContext", db.hasDeadline, db.deadline, db.calls},
		{"ListRooms", rooms.hasDeadline, rooms.deadline, rooms.calls},
	} {
		if c.checkCalls == 0 {
			t.Fatalf("%s was never called", c.name)
		}
		if !c.has {
			t.Errorf("%s ran without a deadline; want the ~%v probe budget", c.name, healthReadyTimeout)
			continue
		}
		low := before.Add(healthReadyTimeout - time.Second)
		high := before.Add(healthReadyTimeout + time.Second)
		if c.deadline.Before(low) || c.deadline.After(high) {
			t.Errorf("%s deadline = %v, want ~%v after %v", c.name, c.deadline, healthReadyTimeout, before)
		}
	}
}

// TestHealthReadyHungChecksBoundedByRequestContext verifies the probe derives
// its budget from the request context, not from Background: with a canceled
// request the hung checks fail immediately instead of blocking for the full
// budget, and the endpoint still answers 503 with both checks reported.
func TestHealthReadyHungChecksBoundedByRequestContext(t *testing.T) {
	db := &fakeDBPinger{block: true}
	rooms := &fakeLKChecker{block: true}

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	start := time.Now()
	healthReady(db, rooms).ServeHTTP(rec, req)
	elapsed := time.Since(start)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	var resp readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if resp.Checks.Database != "unavailable" || resp.Checks.LiveKit != "unavailable" {
		t.Errorf("checks = %+v, want both unavailable (canceled probe context fails the checks)", resp.Checks)
	}
	if elapsed > time.Second {
		t.Errorf("probe took %v on a canceled request; want it to stop immediately, not wait out the %v budget", elapsed, healthReadyTimeout)
	}
}

// TestHealthReadyHungDatabaseDoesNotMisreportLiveKit pins the reason the two
// checks run concurrently under the shared budget: a database check that
// consumes the whole budget (a SQLite write lock held past the probe
// deadline) must report the database as unavailable without cascading the
// expired context into "unavailable" for a healthy LiveKit — otherwise an
// operator following the alert restarts the wrong dependency. The request
// context carries a short deadline so the test does not wait out the full
// 3 s budget.
func TestHealthReadyHungDatabaseDoesNotMisreportLiveKit(t *testing.T) {
	db := &fakeDBPinger{block: true}
	rooms := &fakeLKChecker{}

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	healthReady(db, rooms).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	wantBody := `{"status":"unavailable","checks":{"database":"unavailable","livekit":"ok"}}`
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody {
		t.Errorf("body = %q, want %q (a hung database must not misreport a healthy LiveKit)", got, wantBody)
	}
	if rooms.calls != 1 {
		t.Errorf("ListRooms called %d times, want 1", rooms.calls)
	}
}

// fakeStreamTerminator stands in for the service.StreamService the webhook
// calls; it records calls and never actually ends a stream.
type fakeStreamTerminator struct {
	calls int
}

func (f *fakeStreamTerminator) EndActiveStreamByIngress(ctx context.Context, ingressID string) error {
	f.calls++
	return nil
}

// TestLivekitWebhookRejectsOversizedBody pins the body cap: the whole
// payload is buffered by the signature verifier BEFORE any signature check,
// so an anonymous oversized request must be rejected without reaching the
// stream cleanup (and still answered 200 to avoid LiveKit retries).
func TestLivekitWebhookRejectsOversizedBody(t *testing.T) {
	streams := &fakeStreamTerminator{}
	provider := auth.NewSimpleKeyProvider("devkey", "devsecret")

	body := strings.NewReader(strings.Repeat("a", int(webhookMaxBodyBytes)+1))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/livekit", body)
	rec := httptest.NewRecorder()
	livekitWebhook(streams, provider).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (oversized bodies are answered 200 like other verification failures)", rec.Code, http.StatusOK)
	}
	if streams.calls != 0 {
		t.Fatalf("stream cleanup called %d times, want 0 (nothing past the verifier on an oversized body)", streams.calls)
	}
}

// TestLivekitWebhookAcceptsBodyJustUnderLimit proves the cap does not clip
// legitimate webhook payloads: a body of exactly the limit still flows into
// the verifier (it fails signature verification here — no auth header — but
// not with a size error).
func TestLivekitWebhookAcceptsBodyJustUnderLimit(t *testing.T) {
	streams := &fakeStreamTerminator{}
	provider := auth.NewSimpleKeyProvider("devkey", "devsecret")

	body := strings.NewReader(strings.Repeat("a", int(webhookMaxBodyBytes)))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhook/livekit", body)
	rec := httptest.NewRecorder()
	livekitWebhook(streams, provider).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if streams.calls != 0 {
		t.Fatalf("stream cleanup called %d times, want 0 (unsigned body must not be processed)", streams.calls)
	}
}
