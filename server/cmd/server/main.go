package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/webhook"
	"github.com/vkochetkov/corvoicer/server/internal/api"
	"github.com/vkochetkov/corvoicer/server/internal/api/handlers"
	"github.com/vkochetkov/corvoicer/server/internal/api/middleware"
	"github.com/vkochetkov/corvoicer/server/internal/config"
	"github.com/vkochetkov/corvoicer/server/internal/domain"
	lk "github.com/vkochetkov/corvoicer/server/internal/livekit"
	"github.com/vkochetkov/corvoicer/server/internal/metrics"
	"github.com/vkochetkov/corvoicer/server/internal/repository/sqlite"
	"github.com/vkochetkov/corvoicer/server/internal/service"
)

//go:embed migrations/001_initial_schema.sql
var migration001 string

//go:embed migrations/002_drop_source_columns.sql
var migration002 string

//go:embed migrations/003_add_muted_by_owner.sql
var migration003 string

//go:embed migrations/004_add_kicked.sql
var migration004 string

//go:embed migrations/005_room_details.sql
var migration005 string

//go:embed migrations/006_cinema.sql
var migration006 string

//go:embed migrations/007_chat.sql
var migration007 string

//go:embed migrations/008_delegation.sql
var migration008 string

//go:embed migrations/009_chat_sequence.sql
var migration009 string

func serverMigrations() []sqlite.NamedMigration {
	return []sqlite.NamedMigration{
		{Version: 1, Name: "initial_schema", SQL: migration001},
		{Version: 2, Name: "drop_source_columns", SQL: migration002},
		{Version: 3, Name: "add_muted_by_owner", SQL: migration003},
		{Version: 4, Name: "add_kicked", SQL: migration004},
		{Version: 5, Name: "room_details", SQL: migration005},
		{Version: 6, Name: "cinema", SQL: migration006},
		{Version: 7, Name: "chat", SQL: migration007},
		{Version: 8, Name: "delegation", SQL: migration008},
		{Version: 9, Name: "chat_sequence", SQL: migration009},
	}
}

//go:embed all:dist
var webAssets embed.FS

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel(),
	}))
	slog.SetDefault(logger)

	// Database
	db, err := sqlite.Open(cfg.DatabasePath)
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := sqlite.RunMigrations(db, serverMigrations()); err != nil {
		slog.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	// Repositories
	roomRepo := sqlite.NewRoomRepo(db)
	participantRepo := sqlite.NewParticipantRepo(db)
	streamRepo := sqlite.NewStreamRepo(db)
	if err := streamRepo.RecoverClaims(context.Background()); err != nil {
		slog.Error("failed to restore stream claims", "error", err)
		os.Exit(1)
	}
	messageRepo := sqlite.NewMessageRepo(db)

	// LiveKit
	tokenService := lk.NewTokenService(cfg.LiveKitAPIKey, cfg.LiveKitAPISecret, cfg.LiveKitHost)
	ingressService := lk.NewIngressService(cfg.LiveKitHost, cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)
	roomServiceClient := lk.NewRoomServiceClient(cfg.LiveKitHost, cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)

	// Services
	inviteService := service.NewInviteService(cfg.InviteTokenSecret)
	streamService := service.NewStreamService(roomRepo, participantRepo, streamRepo, ingressService, cfg.WHIPBaseURL)
	roomService := service.NewRoomService(roomRepo, participantRepo, streamRepo, inviteService, roomServiceClient, streamService, cfg.RoomDefaultTTL, cfg.RoomMaxParticipants)
	messageService := service.NewMessageService(messageRepo, participantRepo, cfg.ChatMaxPerRoom)

	// Router
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})

	// Readiness probe: dependency checks (SQLite ping + LiveKit API
	// reachability), run concurrently under one bounded context.
	// /health above stays the static liveness probe; both sit outside
	// /api/v1/. The readiness probe carries its own generous rate-limit
	// bucket (LoadBalancer polling stays far below it, anonymous floods
	// do not); /health and /metrics remain unlimited.
	mux.HandleFunc("GET /health/ready", healthReady(db, roomServiceClient))

	// Prometheus metrics (D-06): exposition endpoint on the default registry
	// (corvoicer_* plus go_/process_). Ops endpoint like the health probes:
	// outside /api/v1/, never rate-limited, not called by the SPA.
	mux.Handle("GET /metrics", metrics.Handler())

	// Register handlers
	roomHandler := handlers.NewRoomHandler(roomService, tokenService, cfg.AdminKeys)
	roomHandler.Register(mux)

	streamHandler := handlers.NewStreamHandler(streamService)
	streamHandler.Register(mux)

	messageHandler := handlers.NewMessageHandler(messageService)
	messageHandler.Register(mux)

	cinemaService := service.NewCinemaService(roomRepo, streamService)
	mux.HandleFunc("POST /api/v1/rooms/{room_id}/cinema", handlers.Cinema(cinemaService))

	// LiveKit webhook — handles ingress_ended events to clean up dead streams
	webhookKeyProvider := auth.NewSimpleKeyProvider(cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)
	mux.HandleFunc("POST /api/v1/webhook/livekit", livekitWebhook(streamService, webhookKeyProvider))

	// SPA serving: embed built frontend assets
	distFS, err := fs.Sub(webAssets, "dist")
	if err != nil {
		slog.Error("failed to create sub filesystem for web assets", "error", err)
		os.Exit(1)
	}
	fileServer := http.FileServer(http.FS(distFS))
	mux.Handle("GET /", spaHandler(fileServer, distFS))

	// Rate limiting (D-02): per-client token buckets keyed by the
	// transport-level RemoteAddr host — proxy headers are ignored unless
	// the peer itself is a trusted proxy (TRUSTED_PROXY_CIDRS), in which
	// case the key is the X-Real-IP the proxy overwrites unconditionally,
	// restoring per-client buckets behind a reverse proxy. General bucket
	// for every /api/v1/ request except the LiveKit webhook (a trusted
	// channel from the LiveKit Server whose body is capped before
	// verification — see livekitWebhook); a stricter bucket additionally
	// for POST .../messages, a chat bucket for POST .../chat and a generous
	// bucket for /health/ready (every method: the "GET /health/ready" route
	// also serves HEAD), the only limited path outside /api/v1_. /health,
	// /metrics and the SPA are never limited.
	rateLimiter := middleware.NewRateLimiter(middleware.RateLimits{
		General: middleware.BucketLimits{
			RefillPerSecond: cfg.RateLimitGeneralPerSecond,
			Burst:           float64(cfg.RateLimitGeneralBurst),
		},
		Messages: middleware.BucketLimits{
			RefillPerSecond: cfg.RateLimitMessagesPerSecond,
			Burst:           float64(cfg.RateLimitMessagesBurst),
		},
		Chat: middleware.BucketLimits{
			RefillPerSecond: cfg.RateLimitChatPerSecond,
			Burst:           float64(cfg.RateLimitChatBurst),
		},
		Readiness: middleware.BucketLimits{
			RefillPerSecond: cfg.RateLimitReadinessPerSecond,
			Burst:           float64(cfg.RateLimitReadinessBurst),
		},
		TrustedProxies: cfg.TrustedProxyCIDRs,
	}, nil)
	defer rateLimiter.Stop()

	// Middleware chain: metrics -> request-id -> recovery -> logger -> CORS -> rate-limit -> router.
	// The metrics middleware is outermost so it counts every response,
	// including the rate limiter's 429s and the 500s Recovery writes for
	// panics. The rate limiter sits innermost, so CORS preflights
	// short-circuit before it and every 429 it emits is logged (Logger) and
	// carries X-Request-ID (RequestID).
	var handler http.Handler = mux
	handler = rateLimiter.Middleware(handler)
	handler = middleware.CORS(cfg.AllowedOrigins)(handler)
	handler = middleware.Logger(handler)
	handler = middleware.Recovery(handler)
	handler = middleware.RequestID(handler)
	handler = metrics.HTTPMiddleware(handler)

	srv := &http.Server{
		Addr:         cfg.BindAddr + ":" + cfg.Port,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Background jobs: room/message cleanup with each pass reported to the
	// cleanup metrics, and the active-entity gauges refreshed every 30 s.
	cleanup := sqlite.NewCleanupRunner(roomRepo, messageRepo)
	go streamService.RetryStops(ctx, streamRepo)
	go cleanup.Start(ctx, 5*time.Minute, cfg.ChatRetentionDays, cleanupReporter)

	// Close reconciliation: CloseRoom commits the closed status first and
	// then disconnects participants best-effort; this pass re-runs the
	// disconnects and the left_at writes for closed rooms that are not yet
	// expired, on the same 5-minute cadence as the cleanup runner.
	go runCloseReconciliation(ctx, roomService, 5*time.Minute)

	go metrics.StartGaugeCollector(ctx, statsSource{
		rooms:        roomRepo,
		participants: participantRepo,
		streams:      streamRepo,
	}, gaugeRefreshInterval)

	go func() {
		if cfg.TLSEnabled() {
			slog.Info("starting control-api server (HTTPS)", "addr", cfg.BindAddr, "port", cfg.Port)
			if err := srv.ListenAndServeTLS(cfg.TLSCertPath, cfg.TLSKeyPath); err != nil && err != http.ErrServerClosed {
				slog.Error("server error", "error", err)
				os.Exit(1)
			}
		} else {
			slog.Info("starting control-api server (HTTP)", "addr", cfg.BindAddr, "port", cfg.Port)
			if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				slog.Error("server error", "error", err)
				os.Exit(1)
			}
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down server")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("server shutdown error", "error", err)
	}

	slog.Info("server stopped")
}

func spaHandler(fileServer http.Handler, fsys fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			fileServer.ServeHTTP(w, r)
			return
		}
		// Try to open the file; if it exists, serve it directly
		f, err := fsys.Open(path)
		if err != nil {
			// File not found — serve index.html for SPA client-side routing
			r.URL.Path = "/"
			fileServer.ServeHTTP(w, r)
			return
		}
		f.Close()
		fileServer.ServeHTTP(w, r)
	}
}

// healthReadyTimeout bounds the whole readiness probe. It is deliberately
// shorter than livekit.DefaultCallTimeout (10s): an unready dependency must
// produce a fast 503, not a hanging probe, so load balancers react quickly.
const healthReadyTimeout = 3 * time.Second

// dbPinger is the database health surface the readiness probe needs;
// *sql.DB satisfies it via PingContext.
type dbPinger interface {
	PingContext(ctx context.Context) error
}

// lkChecker is the LiveKit health surface the readiness probe needs;
// *lk.RoomServiceClient satisfies it via ListRooms.
type lkChecker interface {
	ListRooms(ctx context.Context) error
}

// readinessChecks reports per-dependency status: "ok" or "unavailable",
// never error details.
type readinessChecks struct {
	Database string `json:"database"`
	LiveKit  string `json:"livekit"`
}

type readinessResponse struct {
	Status string          `json:"status"`
	Checks readinessChecks `json:"checks"`
}

// healthReady is the readiness probe (GET /health/ready). It answers 200 when
// the database answers a ping and the LiveKit Server API answers a room-list
// call, and 503 otherwise — a load balancer or orchestrator removes the
// instance from rotation on 503 while the process itself may stay up
// (GET /health is the liveness probe). The two checks run concurrently under
// the shared budget, each getting the full ~3 s: a slow or hung first
// dependency must not eat into the second's budget, so the body always
// reports every dependency's own state instead of cascading a timeout into
// "unavailable" for a healthy dependency. Failure reasons are logged
// server-side and never leaked to the client.
func healthReady(db dbPinger, rooms lkChecker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthReadyTimeout)
		defer cancel()

		checks := readinessChecks{Database: "ok", LiveKit: "ok"}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := db.PingContext(ctx); err != nil {
				checks.Database = "unavailable"
				slog.Warn("readiness: database ping failed", "error", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := rooms.ListRooms(ctx); err != nil {
				checks.LiveKit = "unavailable"
				slog.Warn("readiness: livekit list rooms failed", "error", err)
			}
		}()
		wg.Wait()

		resp := readinessResponse{Status: "ok", Checks: checks}
		status := http.StatusOK
		if checks.Database != "ok" || checks.LiveKit != "ok" {
			status = http.StatusServiceUnavailable
			resp.Status = "unavailable"
		}
		api.WriteJSON(w, status, resp)
	}
}

// streamTerminator is the stream termination surface the LiveKit webhook needs.
// *service.StreamService satisfies it; the webhook never touches repositories.
type streamTerminator interface {
	EndActiveStreamByIngress(ctx context.Context, ingressID string) error
}

// Bound the webhook lookup. The service uses separate detached timeouts
// for Ingress retirement and persistence, even after the publication ends.
const webhookCleanupTimeout = 15 * time.Second

// webhookMaxBodyBytes caps the webhook request body BEFORE signature
// verification: ReceiveWebhookEvent (livekit/protocol) reads the whole body
// into memory with io.ReadAll and only then checks the auth header and the
// SHA-256 signature, so this cap is what bounds the memory cost of an
// anonymous request. LiveKit events are small protobuf-JSON documents, so
// 256 KiB is a generous ceiling, and the limit is enforced before any
// secret-dependent work runs.
const webhookMaxBodyBytes int64 = 256 << 10

// livekitWebhook handles LiveKit webhook events.
// When an ingress ends unexpectedly (OBS crash, network loss), this cleans up
// the stream slot so the broadcaster can start a new stream.
func livekitWebhook(streams streamTerminator, provider *auth.SimpleKeyProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Cap the body before anything reads it: verification itself
		// buffers the whole payload, so the limit must come first to
		// bound the pre-verification memory footprint of anonymous
		// requests. The error path is shared with signature failures
		// (counted in metrics, answered 200 to avoid LiveKit retries).
		r.Body = http.MaxBytesReader(w, r.Body, webhookMaxBodyBytes)

		// Verify webhook signature before processing
		event, err := webhook.ReceiveWebhookEvent(r, provider)
		if err != nil {
			metrics.IncWebhookError("verify")
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				slog.Error("webhook: body exceeds size limit", "limit_bytes", webhookMaxBodyBytes)
			} else {
				slog.Error("webhook: signature validation failed", "error", err)
			}
			w.WriteHeader(http.StatusOK) // 200 to avoid LiveKit retries
			return
		}

		// Every verified event is counted, even the ones ignored below.
		metrics.IncWebhookEvent(event.Event)

		if event.Event != "ingress_ended" {
			w.WriteHeader(http.StatusOK)
			return
		}

		ingress := event.IngressInfo
		if ingress == nil || ingress.ParticipantIdentity == "" {
			w.WriteHeader(http.StatusOK)
			return
		}

		// Only handle stream-participant identities ("stream:<room_id>")
		if !strings.HasPrefix(ingress.ParticipantIdentity, lk.StreamIdentityPrefix) {
			w.WriteHeader(http.StatusOK)
			return
		}

		// Detach from the request cancellation but keep a bound, so a dropped
		// webhook connection cannot abort the persistence cleanup.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), webhookCleanupTimeout)
		defer cancel()

		if err := streams.EndActiveStreamByIngress(ctx, ingress.IngressId); err != nil {
			if !errors.Is(err, domain.ErrStreamNotActive) {
				metrics.IncWebhookError("handle")
				slog.Error("webhook: failed to end stream by ingress", "ingress_id", ingress.IngressId, "error", err)
			}
			w.WriteHeader(http.StatusOK)
			return
		}

		slog.Info("webhook: cleaned up dead stream", "ingress_id", ingress.IngressId)
		w.WriteHeader(http.StatusOK)
	}
}

// gaugeRefreshInterval is how often the active-entity gauges are re-counted.
// Gauges are point-in-time aggregates, so a coarse interval is enough and
// keeps the counting queries off the request path.
const gaugeRefreshInterval = 30 * time.Second

// statsSource adapts the repositories' CountActive methods to
// metrics.StatsSource. The metrics package knows nothing about persistence;
// the adapter lives in the composition root like the other narrow interfaces.
type statsSource struct {
	rooms        *sqlite.RoomRepo
	participants *sqlite.ParticipantRepo
	streams      *sqlite.StreamRepo
}

func (s statsSource) CountActiveRooms(ctx context.Context) (int, error) {
	return s.rooms.CountActive(ctx)
}

func (s statsSource) CountActiveParticipants(ctx context.Context) (int, error) {
	return s.participants.CountActive(ctx)
}

func (s statsSource) CountActiveStreams(ctx context.Context) (int, error) {
	return s.streams.CountActive(ctx)
}

// cleanupReporter forwards one cleanup pass's stats to the cleanup metrics:
// deleted rows per kind, plus one error increment per failed step.
func cleanupReporter(stats sqlite.CleanupStats) {
	metrics.AddCleanupDeleted("rooms", stats.DeletedRooms)
	metrics.AddCleanupDeleted("messages", stats.DeletedMessages)
	if stats.RoomErrors > 0 {
		metrics.IncCleanupError("rooms")
	}
	if stats.MessageErrors > 0 {
		metrics.IncCleanupError("messages")
	}
}

// runCloseReconciliation periodically re-runs the best-effort close effects
// for closed rooms that are not yet expired (see
// RoomService.ReconcileClosedRooms): a participant whose removal failed
// during close stays connected to a room that already rejects every join and
// rejoin; the pass re-attempts the disconnect + left_at pair on every tick
// (a session whose removal failed is left active for the next tick), so the
// orphan's lifetime is bounded by the room's expiry. The pass also ends any
// active stream still attached to a closed room: a start slipping past
// CloseRoom's post-commit re-read leaves exactly such an orphan (live WHIP
// ingress, 409-locked slot), which the pass terminates on every tick while
// the room is closed and unexpired. The immediate first pass also covers
// orphans left by a restart after a partial close.
func runCloseReconciliation(ctx context.Context, rooms *service.RoomService, interval time.Duration) {
	run := func() {
		if err := rooms.ReconcileClosedRooms(ctx); err != nil {
			slog.Error("close reconciliation failed", "error", err)
		}
	}
	run()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
