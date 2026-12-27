package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// rateLimitTestLimits mirrors the production constants from
// internal/config: general 10 rps / burst 20, messages 1 rps / burst 5,
// chat 2 rps / burst 10, readiness 5 rps / burst 10.
var rateLimitTestLimits = RateLimits{
	General:   BucketLimits{RefillPerSecond: 10, Burst: 20},
	Messages:  BucketLimits{RefillPerSecond: 1, Burst: 5},
	Chat:      BucketLimits{RefillPerSecond: 2, Burst: 10},
	Readiness: BucketLimits{RefillPerSecond: 5, Burst: 10},
}

// fakeClock is a deterministic Clock: tests advance it explicitly instead
// of sleeping, so bucket refill is verified without real time passing.
type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func newTestRateLimiter(t *testing.T) (*RateLimiter, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	rl := NewRateLimiter(rateLimitTestLimits, clock)
	t.Cleanup(rl.Stop)
	return rl, clock
}

// newRateLimitedHandler wraps an always-OK handler in the limiter.
func newRateLimitedHandler(rl *RateLimiter) http.Handler {
	return rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
}

// doRateLimitedRequest performs one request through the handler with the
// given peer address and returns the recorder.
func doRateLimitedRequest(h http.Handler, method, path, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRateLimitGeneralBurstThen429(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"

	for i := 0; i < 20; i++ {
		rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d within burst: status = %d, want %d", i+1, rec.Code, http.StatusOK)
		}
	}

	rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status after burst = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	want := "{\"error\":{\"code\":\"RATE_LIMITED\",\"message\":\"rate limit exceeded\"}}\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("unexpected response body:\n got: %q\nwant: %q", got, want)
	}
}

func TestRateLimitGeneralBucketRecoversOverTime(t *testing.T) {
	rl, clock := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"

	for i := 0; i < 20; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
			t.Fatalf("request %d within burst: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected 429 with a drained bucket before any refill")
	}

	// 250 ms at 10 rps refills 2.5 tokens — the next two requests pass,
	// the third is limited again. No real sleep involved: the clock is fake.
	clock.advance(250 * time.Millisecond)
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("status after 250ms refill = %d, want %d (bucket must recover over time)", rec.Code, http.StatusOK)
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("status after 250ms refill (2nd token) = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status with only 0.5 tokens left = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
}

func TestRateLimitMessagesBucketRecoversOverTime(t *testing.T) {
	rl, clock := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"
	post := func() *httptest.ResponseRecorder {
		return doRateLimitedRequest(h, http.MethodPost, "/api/v1/rooms/room-1/messages", addr)
	}

	for i := 0; i < 5; i++ {
		if rec := post(); rec.Code != http.StatusOK {
			t.Fatalf("message %d within burst: status = %d", i+1, rec.Code)
		}
	}
	if rec := post(); rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected 429 after the messages burst")
	}

	// 1 rps: 500 ms refills half a token (still limited), another 500 ms
	// completes one full token.
	clock.advance(500 * time.Millisecond)
	if rec := post(); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status after 500ms at 1 rps = %d, want %d (half a token is not enough)", rec.Code, http.StatusTooManyRequests)
	}
	clock.advance(500 * time.Millisecond)
	if rec := post(); rec.Code != http.StatusOK {
		t.Fatalf("status after 1s refill = %d, want %d (messages bucket must recover over time)", rec.Code, http.StatusOK)
	}
}

func TestRateLimitIndependentBucketsPerIP(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)

	for i := 0; i < 20; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000"); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000"); rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected 429 for the drained address")
	}

	// A different IP has its own bucket.
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.2:1000"); rec.Code != http.StatusOK {
		t.Fatalf("status from a second IP = %d, want %d (buckets are per IP)", rec.Code, http.StatusOK)
	}

	// Different ports of the same host share the bucket (key = host of RemoteAddr).
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:9999"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status from another port of the drained host = %d, want %d (key is the RemoteAddr host)", rec.Code, http.StatusTooManyRequests)
	}

	// IPv6 peers are keyed by their bare host too.
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "[2001:db8::1]:443"); rec.Code != http.StatusOK {
		t.Fatalf("status from an IPv6 peer = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestRateLimitExemptPathsAreNotLimited(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)

	// 60 requests each: far above any burst, so any of these paths being
	// limited would produce a 429. /health/ready is deliberately absent:
	// it carries its own readiness bucket (see the readiness tests).
	paths := []string{
		"/health",
		"/metrics",
		"/",
		"/index.html",
		"/api",
		"/api/v1/webhook/livekit", // trusted channel from the LiveKit Server
	}
	for _, path := range paths {
		for i := 0; i < 60; i++ {
			rec := doRateLimitedRequest(h, http.MethodGet, path, "192.0.2.1:1000")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s request %d: status = %d, want %d (path must not be rate limited)", path, i+1, rec.Code, http.StatusOK)
			}
		}
	}
	for i := 0; i < 60; i++ {
		rec := doRateLimitedRequest(h, http.MethodPost, "/api/v1/webhook/livekit", "192.0.2.1:1000")
		if rec.Code != http.StatusOK {
			t.Fatalf("webhook POST %d: status = %d, want %d (the webhook must not be rate limited)", i+1, rec.Code, http.StatusOK)
		}
	}

	rl.mu.Lock()
	clients := len(rl.clients)
	rl.mu.Unlock()
	if clients != 0 {
		t.Fatalf("exempt requests created %d bucket entries, want 0", clients)
	}
}

func TestRateLimitMessagesStrictBucket(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"
	messagesPath := "/api/v1/rooms/room-1/messages"

	for i := 0; i < 5; i++ {
		rec := doRateLimitedRequest(h, http.MethodPost, messagesPath, addr)
		if rec.Code != http.StatusOK {
			t.Fatalf("message POST %d within burst: status = %d", i+1, rec.Code)
		}
	}
	rec := doRateLimitedRequest(h, http.MethodPost, messagesPath, addr)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th message POST: status = %d, want %d (strict messages bucket)", rec.Code, http.StatusTooManyRequests)
	}

	// Only the strict bucket is exhausted: the general bucket still has
	// 15 tokens, so other requests from the same IP pass...
	if rec := doRateLimitedRequest(h, http.MethodGet, messagesPath, addr); rec.Code != http.StatusOK {
		t.Fatalf("GET .../messages after strict exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := doRateLimitedRequest(h, http.MethodPost, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/rooms after strict exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}

	// ...and a rejected message POST does not drain the general bucket:
	// 13 tokens remain after the two requests above, so the 14th request
	// is the first to be limited.
	for i := 0; i < 13; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
			t.Fatalf("general-bucket request %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("general bucket exhausted one request early or late: status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
}

func TestRateLimitChatBucket(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"
	chatPath := "/api/v1/rooms/room-1/chat"

	for i := 0; i < 10; i++ {
		rec := doRateLimitedRequest(h, http.MethodPost, chatPath, addr)
		if rec.Code != http.StatusOK {
			t.Fatalf("chat POST %d within burst: status = %d", i+1, rec.Code)
		}
	}
	rec := doRateLimitedRequest(h, http.MethodPost, chatPath, addr)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th chat POST: status = %d, want %d (chat bucket)", rec.Code, http.StatusTooManyRequests)
	}

	// The chat bucket is independent of the messages bucket: a drained chat
	// bucket leaves the stricter message-endpoint bucket untouched.
	if rec := doRateLimitedRequest(h, http.MethodPost, "/api/v1/rooms/room-1/messages", addr); rec.Code != http.StatusOK {
		t.Fatalf("POST .../messages after chat exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}
	// Only POST consumes the chat bucket: a chat sync GET stays on the
	// general bucket.
	if rec := doRateLimitedRequest(h, http.MethodGet, chatPath, addr); rec.Code != http.StatusOK {
		t.Fatalf("GET .../chat after chat exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestRateLimitReadinessBucketBurstThen429(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"

	for i := 0; i < 10; i++ {
		rec := doRateLimitedRequest(h, http.MethodGet, "/health/ready", addr)
		if rec.Code != http.StatusOK {
			t.Fatalf("probe %d within burst: status = %d, want %d", i+1, rec.Code, http.StatusOK)
		}
	}
	rec := doRateLimitedRequest(h, http.MethodGet, "/health/ready", addr)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("probe after burst: status = %d, want %d (the readiness bucket must cap anonymous floods)", rec.Code, http.StatusTooManyRequests)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	want := "{\"error\":{\"code\":\"RATE_LIMITED\",\"message\":\"rate limit exceeded\"}}\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("unexpected response body:\n got: %q\nwant: %q", got, want)
	}
}

func TestRateLimitReadinessBucketAppliesToEveryMethod(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"

	// The mux registers the probe as "GET /health/ready", which per
	// net/http also serves HEAD, and every other verb still passes this
	// middleware before the mux answers 405 — so no method may bypass
	// the bucket (a one-word verb change must not unlock unlimited
	// full-cost probes). Drain the burst (10) with mixed-method probes.
	mixed := []string{
		http.MethodGet, http.MethodHead,
		http.MethodGet, http.MethodHead,
		http.MethodGet, http.MethodHead,
		http.MethodGet, http.MethodHead,
		http.MethodGet, http.MethodHead,
	}
	for i, method := range mixed {
		if rec := doRateLimitedRequest(h, method, "/health/ready", addr); rec.Code != http.StatusOK {
			t.Fatalf("%s probe %d within burst: status = %d, want %d", method, i+1, rec.Code, http.StatusOK)
		}
	}

	// With the bucket drained, every method is limited: HEAD and GET
	// (both routed to the full-cost readiness handler) as well as verbs
	// the mux itself would answer 405.
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
		if rec := doRateLimitedRequest(h, method, "/health/ready", addr); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%s after burst: status = %d, want %d (the readiness bucket must be method-agnostic)", method, rec.Code, http.StatusTooManyRequests)
		}
	}
}

func TestRateLimitReadinessBucketIndependentOfAPIBuckets(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.1:1000"

	// Drain the readiness bucket: 10 probes (burst 10).
	for i := 0; i < 10; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/health/ready", addr); rec.Code != http.StatusOK {
			t.Fatalf("probe %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/health/ready", addr); rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected 429 with a drained readiness bucket")
	}

	// The general and messages buckets are untouched: API traffic from
	// the same client still passes.
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/rooms after readiness exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := doRateLimitedRequest(h, http.MethodPost, "/api/v1/rooms/room-1/messages", addr); rec.Code != http.StatusOK {
		t.Fatalf("POST .../messages after readiness exhaustion: status = %d, want %d", rec.Code, http.StatusOK)
	}

	// The liveness probe stays unlimited even from a drained client.
	for i := 0; i < 30; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/health", addr); rec.Code != http.StatusOK {
			t.Fatalf("GET /health request %d: status = %d, want %d (liveness is never limited)", i+1, rec.Code, http.StatusOK)
		}
	}

	// ...and draining the general bucket does not limit the readiness
	// probe either. A fresh client keeps the token arithmetic simple.
	addr2 := "192.0.2.2:1000"
	for i := 0; i < 20; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr2); rec.Code != http.StatusOK {
			t.Fatalf("general-bucket request %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr2); rec.Code != http.StatusTooManyRequests {
		t.Fatal("expected 429 with a drained general bucket")
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/health/ready", addr2); rec.Code != http.StatusOK {
		t.Fatalf("GET /health/ready after general exhaustion: status = %d, want %d (buckets are independent)", rec.Code, http.StatusOK)
	}
}

// newTrustedProxyLimiter builds a limiter that trusts the loopback network
// as a proxy, with a fresh fake clock.
func newTrustedProxyLimiter(t *testing.T) (*RateLimiter, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	_, loopback, err := net.ParseCIDR("127.0.0.1/32")
	if err != nil {
		t.Fatalf("parse test CIDR: %v", err)
	}
	limits := rateLimitTestLimits
	limits.TrustedProxies = []*net.IPNet{loopback}
	rl := NewRateLimiter(limits, clock)
	t.Cleanup(rl.Stop)
	return rl, clock
}

// doProxiedRequest performs one request with the given peer address and
// X-Real-IP header value and returns the recorder.
func doProxiedRequest(h http.Handler, method, path, remoteAddr, realIP string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	if realIP != "" {
		req.Header.Set("X-Real-IP", realIP)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRateLimitTrustedProxyKeysBucketsByRealIP(t *testing.T) {
	rl, _ := newTrustedProxyLimiter(t)
	h := newRateLimitedHandler(rl)

	// Two clients behind the trusted proxy: separate buckets keyed by the
	// X-Real-IP the proxy sets, so one client's burst leaves the other's
	// untouched — the aggregation bug behind a reverse proxy.
	for i := 0; i < 20; i++ {
		rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "203.0.113.1")
		if rec.Code != http.StatusOK {
			t.Fatalf("client A request %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "203.0.113.1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("client A after burst: status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "203.0.113.2"); rec.Code != http.StatusOK {
		t.Fatalf("client B: status = %d, want %d (per-client buckets behind the trusted proxy)", rec.Code, http.StatusOK)
	}

	// A trusted-proxy request without the header falls back to the proxy
	// address itself and shares that bucket (local probes, ops curl).
	for i := 0; i < 20; i++ {
		rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("headerless request %d: status = %d", i+1, rec.Code)
		}
	}
	if rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("headerless after burst: status = %d, want %d (the proxy address is its own bucket)", rec.Code, http.StatusTooManyRequests)
	}
}

func TestRateLimitUntrustedPeerCannotRotateBucketsWithRealIPHeader(t *testing.T) {
	rl, _ := newTrustedProxyLimiter(t)
	h := newRateLimitedHandler(rl)

	// A peer outside the trusted networks claims a different X-Real-IP on
	// every request: the header must be ignored there, or an attacker
	// would rotate to a fresh bucket per request.
	for i := 0; i < 20; i++ {
		rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000", fmt.Sprintf("203.0.113.%d", i+1))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i+1, rec.Code)
		}
	}
	rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000", "203.0.113.99")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d (X-Real-IP from an untrusted peer must not widen the key space)", rec.Code, http.StatusTooManyRequests)
	}
}

func TestRateLimitTrustedProxyInvalidRealIPFallsBackToPeer(t *testing.T) {
	rl, _ := newTrustedProxyLimiter(t)
	h := newRateLimitedHandler(rl)

	// A malformed header value from the trusted proxy must not create a
	// garbage key or panic: it falls back to the peer address.
	for i := 0; i < 20; i++ {
		rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "not-an-ip")
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i+1, rec.Code)
		}
	}
	rec := doProxiedRequest(h, http.MethodGet, "/api/v1/rooms", "127.0.0.1:1000", "not-an-ip")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d (malformed X-Real-IP falls back to the shared peer bucket)", rec.Code, http.StatusTooManyRequests)
	}
}

func TestIsMessagePost(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/api/v1/rooms/room-1/messages", true},
		{http.MethodGet, "/api/v1/rooms/room-1/messages", false},
		{http.MethodPost, "/api/v1/rooms/join", false},
		{http.MethodPost, "/api/v1/rooms/preview", false},
		{http.MethodPost, "/api/v1/rooms", false},
		{http.MethodPost, "/api/v1/rooms/room-1/stream/start", false},
		{http.MethodPost, "/messages", false},
		{http.MethodPost, "/api/v1/messages", false},
	}
	for _, c := range cases {
		if got := isMessagePost(c.path, c.method); got != c.want {
			t.Errorf("isMessagePost(%q, %q) = %v, want %v", c.path, c.method, got, c.want)
		}
	}
}

func TestIsChatPost(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/api/v1/rooms/room-1/chat", true},
		{http.MethodGet, "/api/v1/rooms/room-1/chat", false},
		{http.MethodPost, "/api/v1/rooms/room-1/messages", false},
		{http.MethodPost, "/api/v1/rooms/room-1/stream/start", false},
		{http.MethodPost, "/api/v1/chat", false},
		{http.MethodPost, "/chat", false},
	}
	for _, c := range cases {
		if got := isChatPost(c.path, c.method); got != c.want {
			t.Errorf("isChatPost(%q, %q) = %v, want %v", c.path, c.method, got, c.want)
		}
	}
}

func TestClientIP(t *testing.T) {
	cases := []struct {
		remoteAddr string
		want       string
	}{
		{"192.0.2.1:1234", "192.0.2.1"},
		{"[2001:db8::1]:443", "2001:db8::1"},
		{"192.0.2.1", "192.0.2.1"},
		{"10.0.0.5:55555", "10.0.0.5"},
	}
	for _, c := range cases {
		if got := clientIP(c.remoteAddr); got != c.want {
			t.Errorf("clientIP(%q) = %q, want %q", c.remoteAddr, got, c.want)
		}
	}
}

func TestRateLimitIgnoresForwardedHeaders(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)

	// Each request claims a different forwarded identity, but the peer
	// address is the same — so all of them share one bucket and the 21st
	// is limited. Proxy headers must never widen the key space.
	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/rooms", nil)
		req.RemoteAddr = "192.0.2.1:1000"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		req.Header.Set("X-Real-IP", fmt.Sprintf("198.51.100.%d", i+1))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i+1, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/rooms", nil)
	req.RemoteAddr = "192.0.2.1:1000"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d (forwarded headers must not create separate buckets)", rec.Code, http.StatusTooManyRequests)
	}
}

func TestRateLimitedResponseCarriesRequestID(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	// Production chain order: RequestID wraps the limiter, so even the
	// 429 envelope carries the server-generated id.
	h := RequestID(rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	addr := "192.0.2.1:1000"

	for i := 0; i < 20; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i+1, rec.Code)
		}
	}
	rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if id := rec.Header().Get(HeaderRequestID); id == "" {
		t.Fatal("429 response must carry the X-Request-ID header")
	}
}

func TestRateLimitSweepRemovesIdleBuckets(t *testing.T) {
	rl, clock := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)
	addr := "192.0.2.9:1000"

	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	// idleTTL is max(20/10, 5/1) = 5s: one second of idleness keeps the entry.
	clock.advance(1 * time.Second)
	rl.sweep(clock.Now())
	if clients := len(rl.clients); clients != 1 {
		t.Fatalf("after 1s idle: %d client entries, want 1", clients)
	}

	// Past idleTTL the entry is gone (its buckets are full by then, so
	// removal is behavior-neutral) and the next request starts fresh.
	clock.advance(10 * time.Second)
	rl.sweep(clock.Now())
	if clients := len(rl.clients); clients != 0 {
		t.Fatalf("after 11s idle: %d client entries, want 0 (sweeper must remove idle buckets)", clients)
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", addr); rec.Code != http.StatusOK {
		t.Fatalf("status after sweep = %d, want %d (fresh bucket)", rec.Code, http.StatusOK)
	}
}

func TestRateLimiterStopIsIdempotentAndLimiterStillWorks(t *testing.T) {
	rl, _ := newTestRateLimiter(t)
	h := newRateLimitedHandler(rl)

	rl.Stop()
	rl.Stop() // must not panic or block; t.Cleanup calls Stop a third time

	// Stopping only halts the sweeper: limiting still works.
	for i := 0; i < 20; i++ {
		if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000"); rec.Code != http.StatusOK {
			t.Fatalf("request %d after Stop: status = %d", i+1, rec.Code)
		}
	}
	if rec := doRateLimitedRequest(h, http.MethodGet, "/api/v1/rooms", "192.0.2.1:1000"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status after Stop = %d, want %d (limiting must survive Stop)", rec.Code, http.StatusTooManyRequests)
	}
}
