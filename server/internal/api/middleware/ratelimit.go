package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/api"
)

const (
	// apiPrefix is the path scope of the rate limiter: only requests under
	// /api/v1/ are limited. /health, /health/ready, /metrics and the SPA
	// never match the prefix.
	apiPrefix = "/api/v1/"

	// webhookPath is the LiveKit webhook — a trusted, signature-verified
	// channel from LiveKit Server, so it is never rate limited.
	webhookPath = "/api/v1/webhook/livekit"

	// roomsPrefix and messagesSuffix detect the chat-post endpoint that
	// carries the stricter messages bucket:
	// POST /api/v1/rooms/{room_id}/messages.
	roomsPrefix    = "/api/v1/rooms/"
	messagesSuffix = "/messages"

	// rateLimitSweepInterval is how often the background sweeper removes
	// idle buckets.
	rateLimitSweepInterval = time.Minute
)

// Clock is the time source used by the RateLimiter. It is an interface so
// tests can drive token refill deterministically without real sleeps;
// production passes nil and gets the system clock.
type Clock interface {
	Now() time.Time
}

// systemClock is the default Clock.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// BucketLimits describes one token bucket: capacity Burst tokens, refilled
// at RefillPerSecond tokens per second. Every request consumes one token.
type BucketLimits struct {
	RefillPerSecond float64
	Burst           float64
}

// RateLimits groups the per-IP token buckets applied by the rate limiter.
type RateLimits struct {
	// General limits every /api/v1/ request except the LiveKit webhook.
	General BucketLimits
	// Messages additionally limits POST /api/v1/rooms/{room_id}/messages:
	// such a request must pass both buckets.
	Messages BucketLimits
}

// bucket is the token-bucket state of one IP for one limit class.
type bucket struct {
	tokens float64
	last   time.Time
}

// refill advances the bucket to now, adding elapsed tokens at the steady
// refill rate and capping at the burst capacity.
func (b *bucket) refill(now time.Time, limits BucketLimits) {
	elapsed := now.Sub(b.last).Seconds()
	if elapsed <= 0 {
		return
	}
	b.tokens = min(limits.Burst, b.tokens+elapsed*limits.RefillPerSecond)
	b.last = now
}

// refillTime returns how long a fully drained bucket needs to refill to
// capacity at the given limits.
func (l BucketLimits) refillTime() time.Duration {
	if l.RefillPerSecond <= 0 {
		return 0
	}
	return time.Duration(l.Burst / l.RefillPerSecond * float64(time.Second))
}

// clientBuckets is the per-IP rate-limit state.
type clientBuckets struct {
	general  bucket
	messages bucket
	lastSeen time.Time
}

// RateLimiter applies per-IP token-bucket rate limits (D-02). The client
// key is the host part of RemoteAddr — the transport-level peer address.
// Proxy headers such as X-Forwarded-For are never read: a client can forge
// them to dodge per-IP buckets, so only the connection address is trusted.
//
// A background sweeper removes entries whose buckets have been idle long
// enough to have refilled to capacity; recreating them on the next request
// is behavior-neutral. Stop terminates the sweeper and is idempotent; the
// limiter itself keeps working afterwards.
type RateLimiter struct {
	limits RateLimits
	clock  Clock

	mu      sync.Mutex
	clients map[string]*clientBuckets

	idleTTL  time.Duration
	stopCh   chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// NewRateLimiter builds a RateLimiter and starts its background sweeper.
// A nil clock selects the system clock.
func NewRateLimiter(limits RateLimits, clock Clock) *RateLimiter {
	if clock == nil {
		clock = systemClock{}
	}
	rl := &RateLimiter{
		limits:  limits,
		clock:   clock,
		clients: make(map[string]*clientBuckets),
		// A bucket idle for Burst/RefillPerSecond seconds has refilled to
		// capacity, so removing it then is behavior-neutral. Keep the
		// entry while any of its buckets could still be refilling.
		idleTTL: max(limits.General.refillTime(), limits.Messages.refillTime()),
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
	go rl.sweepLoop()
	return rl
}

// Middleware returns the rate-limiting middleware. Requests to paths under
// /api/v1/ — except the signature-verified LiveKit webhook — must pass the
// per-IP general bucket; POST /api/v1/rooms/{room_id}/messages must
// additionally pass the stricter messages bucket. Everything else
// (/health, /health/ready, /metrics, the SPA) is unlimited. Rejected
// requests are answered with 429 RATE_LIMITED.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rl.limited(r) {
			api.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limited reports whether r exceeds its per-IP budget, consuming a token
// from every matching bucket when it does not.
func (rl *RateLimiter) limited(r *http.Request) bool {
	path := r.URL.Path
	if !strings.HasPrefix(path, apiPrefix) {
		return false
	}
	if path == webhookPath {
		return false
	}

	now := rl.clock.Now()
	ip := clientIP(r.RemoteAddr)
	strict := isMessagePost(path, r.Method)

	rl.mu.Lock()
	defer rl.mu.Unlock()
	cb := rl.clients[ip]
	if cb == nil {
		cb = &clientBuckets{
			general:  bucket{tokens: rl.limits.General.Burst, last: now},
			messages: bucket{tokens: rl.limits.Messages.Burst, last: now},
		}
		rl.clients[ip] = cb
	}
	cb.lastSeen = now

	cb.general.refill(now, rl.limits.General)
	cb.messages.refill(now, rl.limits.Messages)

	// Check both buckets first and consume only when both pass, so a
	// request rejected by one bucket does not drain the other.
	if cb.general.tokens < 1 || (strict && cb.messages.tokens < 1) {
		return true
	}
	cb.general.tokens--
	if strict {
		cb.messages.tokens--
	}
	return false
}

// isMessagePost reports whether the request targets the chat-post endpoint
// that carries the stricter messages bucket: POST plus the
// /api/v1/rooms/{room_id}/messages path shape.
func isMessagePost(path, method string) bool {
	return method == http.MethodPost &&
		strings.HasPrefix(path, roomsPrefix) &&
		strings.HasSuffix(path, messagesSuffix)
}

// clientIP extracts the host part of the transport-level peer address.
func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// sweepLoop periodically removes idle buckets until Stop is called.
func (rl *RateLimiter) sweepLoop() {
	defer close(rl.done)
	ticker := time.NewTicker(rateLimitSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-rl.stopCh:
			return
		case <-ticker.C:
			rl.sweep(rl.clock.Now())
		}
	}
}

// sweep removes every client entry idle for at least idleTTL.
func (rl *RateLimiter) sweep(now time.Time) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	for ip, cb := range rl.clients {
		if now.Sub(cb.lastSeen) >= rl.idleTTL {
			delete(rl.clients, ip)
		}
	}
}

// Stop terminates the background sweeper. It is idempotent and safe to
// call multiple times (including concurrently).
func (rl *RateLimiter) Stop() {
	rl.stopOnce.Do(func() {
		close(rl.stopCh)
	})
	<-rl.done
}
