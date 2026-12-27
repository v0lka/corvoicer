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
	// /api/v1/ are limited. /health, /metrics and the SPA never match the
	// prefix.
	apiPrefix = "/api/v1/"

	// webhookPath is the LiveKit webhook — a trusted channel from the
	// LiveKit Server, so it is never rate limited. Its requests carry no
	// client-controlled cost before verification: the handler caps the
	// body at 256 KiB before anything reads it, and signature verification
	// happens before any processing. A 429 here would only risk dropped
	// ingress_ended events (dead-stream cleanup), which the exemption
	// avoids.
	webhookPath = "/api/v1/webhook/livekit"

	// readinessPath is the readiness probe — the only path outside
	// /api/v1/ that carries a bucket (RateLimits.Readiness): every probe
	// drives a SQLite ping and a LiveKit ListRooms call, so an unlimited
	// endpoint would be an anonymous lever on both dependencies. The
	// bucket is deliberately generous: load balancers and orchestrators
	// poll at a fraction of it.
	readinessPath = "/health/ready"

	// realIPHeader names the header a trusted proxy sets to the real
	// client address. Only X-Real-IP is honored (never the append-style
	// X-Forwarded-For): the proxy overwrites X-Real-IP unconditionally,
	// so a client cannot pre-forge the value that reaches the limiter.
	realIPHeader = "X-Real-IP"

	// roomsPrefix, messagesSuffix and chatSuffix detect the two chat write
	// endpoints that carry stricter buckets: POST /api/v1/rooms/{room_id}/messages
	// (the messages bucket) and POST /api/v1/rooms/{room_id}/chat (the chat
	// bucket).
	roomsPrefix    = "/api/v1/rooms/"
	messagesSuffix = "/messages"
	chatSuffix     = "/chat"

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

// RateLimits groups the per-client token buckets applied by the rate limiter.
type RateLimits struct {
	// General limits every /api/v1/ request except the LiveKit webhook.
	General BucketLimits
	// Messages additionally limits POST /api/v1/rooms/{room_id}/messages:
	// such a request must pass both buckets.
	Messages BucketLimits
	// Chat additionally limits POST /api/v1/rooms/{room_id}/chat: every
	// chat command — history sync as well as edits, deletions, reactions
	// and pins — must pass both the general and this chat bucket. It is
	// more generous than Messages because the same path carries the sync
	// poll, but it still bounds how fast one participant can drive
	// room-scoped writes on the single SQLite connection.
	Chat BucketLimits
	// Readiness limits every request to /health/ready — GET and HEAD
	// both reach the readiness handler, and every other verb still hits
	// the bucket before the mux answers 405 — the only limited path
	// outside /api/v1/. Generous, because load balancers and
	// orchestrators poll it routinely while anonymous floods must not
	// drive unbounded dependency checks.
	Readiness BucketLimits
	// TrustedProxies lists proxy networks (TRUSTED_PROXY_CIDRS): when the
	// transport-level peer address falls inside one of them, the bucket
	// key is the X-Real-IP header the proxy overwrites with the real
	// client address. Empty (the default) means proxy headers are never
	// trusted and the key is always the RemoteAddr host.
	TrustedProxies []*net.IPNet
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

// clientBuckets is the per-client rate-limit state.
type clientBuckets struct {
	general   bucket
	messages  bucket
	chat      bucket
	readiness bucket
	lastSeen  time.Time
}

// RateLimiter applies per-client token-bucket rate limits (D-02). The
// default client key is the host part of RemoteAddr — the transport-level
// peer address; proxy headers are ignored, because a client can forge
// them to dodge per-client buckets. The one exception: when the peer
// itself is a configured trusted proxy (TRUSTED_PROXY_CIDRS), the key is
// the X-Real-IP the proxy overwrites unconditionally — the header value
// clients cannot pre-forge. This restores per-client buckets behind the
// reverse proxy while keeping the unforgeability guarantee everywhere
// else.
//
// A background sweeper removes entries whose buckets have been idle long
// enough to have refilled to capacity; recreating them on the next request
// is behavior-neutral. Stop terminates the sweeper and is idempotent; the
// limiter itself keeps working afterwards.
type RateLimiter struct {
	limits         RateLimits
	clock          Clock
	trustedProxies []*net.IPNet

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
		limits:         limits,
		clock:          clock,
		trustedProxies: limits.TrustedProxies,
		clients:        make(map[string]*clientBuckets),
		// A bucket idle for Burst/RefillPerSecond seconds has refilled to
		// capacity, so removing it then is behavior-neutral. Keep the
		// entry while any of its buckets could still be refilling.
		idleTTL: max(limits.General.refillTime(), limits.Messages.refillTime(), limits.Chat.refillTime(), limits.Readiness.refillTime()),
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
	}
	go rl.sweepLoop()
	return rl
}

// Middleware returns the rate-limiting middleware. Requests to paths under
// /api/v1/ — except the LiveKit webhook — must pass the per-client general
// bucket; POST /api/v1/rooms/{room_id}/messages must additionally pass the
// stricter messages bucket and POST /api/v1/rooms/{room_id}/chat must
// additionally pass the chat bucket; every request to /health/ready, whatever
// its method, must pass its own generous readiness bucket. Everything else
// (/health, /metrics, the SPA) is unlimited. Rejected requests are
// answered with 429 RATE_LIMITED.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rl.limited(r) {
			api.WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limited reports whether r exceeds its per-client budget, consuming a
// token from every matching bucket when it does not.
func (rl *RateLimiter) limited(r *http.Request) bool {
	path := r.URL.Path

	// The readiness probe is the one limited path outside /api/v1/.
	// Deliberately method-agnostic: the mux registers the handler as
	// "GET /health/ready", which per net/http also serves HEAD, and the
	// remaining verbs still pass through this middleware before the mux
	// answers 405. Gating on GET would let a one-word verb change (HEAD)
	// bypass the bucket while keeping the probe's full per-request cost.
	readiness := path == readinessPath
	if !readiness && !strings.HasPrefix(path, apiPrefix) {
		return false
	}
	if path == webhookPath {
		return false
	}

	now := rl.clock.Now()
	key := rl.clientKey(r)
	strict := isMessagePost(path, r.Method)
	chat := isChatPost(path, r.Method)

	rl.mu.Lock()
	defer rl.mu.Unlock()
	cb := rl.clients[key]
	if cb == nil {
		cb = &clientBuckets{
			general:   bucket{tokens: rl.limits.General.Burst, last: now},
			messages:  bucket{tokens: rl.limits.Messages.Burst, last: now},
			chat:      bucket{tokens: rl.limits.Chat.Burst, last: now},
			readiness: bucket{tokens: rl.limits.Readiness.Burst, last: now},
		}
		rl.clients[key] = cb
	}
	cb.lastSeen = now

	cb.general.refill(now, rl.limits.General)
	cb.messages.refill(now, rl.limits.Messages)
	cb.chat.refill(now, rl.limits.Chat)
	cb.readiness.refill(now, rl.limits.Readiness)

	if readiness {
		// The probe consumes only its own bucket, and no other request
		// class consumes this one.
		if cb.readiness.tokens < 1 {
			return true
		}
		cb.readiness.tokens--
		return false
	}

	// Check every applicable bucket first and consume only when all pass,
	// so a request rejected by one bucket does not drain the others.
	if cb.general.tokens < 1 || (strict && cb.messages.tokens < 1) || (chat && cb.chat.tokens < 1) {
		return true
	}
	cb.general.tokens--
	if strict {
		cb.messages.tokens--
	}
	if chat {
		cb.chat.tokens--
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

// isChatPost reports whether the request targets the chat command endpoint
// that carries the chat bucket: POST plus the
// /api/v1/rooms/{room_id}/chat path shape.
func isChatPost(path, method string) bool {
	return method == http.MethodPost &&
		strings.HasPrefix(path, roomsPrefix) &&
		strings.HasSuffix(path, chatSuffix)
}

// clientIP extracts the host part of the transport-level peer address.
func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// clientKey resolves the per-client bucket key. The default is the host
// part of RemoteAddr — the transport-level peer. When that peer is inside
// a configured trusted-proxy network, the key is the X-Real-IP header
// instead: the proxy overwrites that header with the real client address
// on every request, so a client cannot pre-forge the value that reaches
// the limiter. From untrusted peers the header is ignored (it would be
// freely forgeable there); a missing or malformed header from a trusted
// peer falls back to the peer address itself.
func (rl *RateLimiter) clientKey(r *http.Request) string {
	host := clientIP(r.RemoteAddr)
	if len(rl.trustedProxies) == 0 {
		return host
	}
	peer := net.ParseIP(host)
	if peer == nil {
		return host
	}
	for _, network := range rl.trustedProxies {
		if network.Contains(peer) {
			if real := net.ParseIP(strings.TrimSpace(r.Header.Get(realIPHeader))); real != nil {
				return real.String()
			}
			return host
		}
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
