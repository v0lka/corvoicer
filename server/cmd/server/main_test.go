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
// its error, modelling a hung LiveKit API.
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
