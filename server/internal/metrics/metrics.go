// Package metrics defines the Prometheus metric set served at GET /metrics
// (D-06). All metrics use the corvoicer_ prefix and are registered with the
// default registry via promauto, so promhttp.Handler() exposes them together
// with the standard go_/process_ collectors. HTTP request metrics come from
// HTTPMiddleware; the webhook, cleanup and gauge metrics are incremented by
// the composition root (server/cmd/server/main.go) through the exported
// functions below — layers below the entry layer never import this package.
package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	webhookEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "corvoicer_webhook_events_total",
		Help: "LiveKit webhook events accepted by signature verification, by event type.",
	}, []string{"event"})

	webhookErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "corvoicer_webhook_errors_total",
		Help: "LiveKit webhook processing failures, by kind: verify (signature validation) or handle (stream cleanup).",
	}, []string{"kind"})

	cleanupDeleted = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "corvoicer_cleanup_deleted_total",
		Help: "Rows deleted by the background cleanup runner, by kind: rooms or messages.",
	}, []string{"kind"})

	cleanupErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "corvoicer_cleanup_errors_total",
		Help: "Failed background cleanup steps, by kind: rooms or messages.",
	}, []string{"kind"})

	activeRooms = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "corvoicer_active_rooms",
		Help: "Rooms currently open and not yet expired.",
	})

	activeParticipants = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "corvoicer_active_participants",
		Help: "Participant sessions currently joined (left_at IS NULL).",
	})

	activeStreams = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "corvoicer_active_streams",
		Help: "Stream sessions currently not ended (ended_at IS NULL).",
	})
)

// IncWebhookEvent counts one LiveKit webhook event of the given type. Call it
// after the webhook signature has been verified, so rejected deliveries are
// not counted as events (they are counted by IncWebhookError instead).
func IncWebhookEvent(event string) {
	webhookEvents.WithLabelValues(event).Inc()
}

// IncWebhookError counts one webhook processing failure of the given kind:
// "verify" for signature validation failures, "handle" for stream cleanup
// failures.
func IncWebhookError(kind string) {
	webhookErrors.WithLabelValues(kind).Inc()
}

// AddCleanupDeleted records rows deleted by a background cleanup pass for
// kind ("rooms" or "messages").
func AddCleanupDeleted(kind string, rows int64) {
	cleanupDeleted.WithLabelValues(kind).Add(float64(rows))
}

// IncCleanupError counts one failed background cleanup step for kind
// ("rooms" or "messages").
func IncCleanupError(kind string) {
	cleanupErrors.WithLabelValues(kind).Inc()
}

// StatsSource is the active-entity counting surface the gauges need. The
// composition root adapts the SQLite repositories' CountActive methods to
// it, so this package stays independent of persistence.
type StatsSource interface {
	CountActiveRooms(ctx context.Context) (int, error)
	CountActiveParticipants(ctx context.Context) (int, error)
	CountActiveStreams(ctx context.Context) (int, error)
}

// UpdateGauges refreshes the active-entity gauges from src. The three counts
// are independent: a failed query leaves that gauge at its previous value and
// is logged server-side, while the others still update.
func UpdateGauges(ctx context.Context, src StatsSource) {
	if rooms, err := src.CountActiveRooms(ctx); err != nil {
		slog.Warn("metrics: count active rooms", "error", err)
	} else {
		activeRooms.Set(float64(rooms))
	}
	if participants, err := src.CountActiveParticipants(ctx); err != nil {
		slog.Warn("metrics: count active participants", "error", err)
	} else {
		activeParticipants.Set(float64(participants))
	}
	if streams, err := src.CountActiveStreams(ctx); err != nil {
		slog.Warn("metrics: count active streams", "error", err)
	} else {
		activeStreams.Set(float64(streams))
	}
}

// StartGaugeCollector refreshes the active-entity gauges once immediately
// and then every interval until ctx is done. It blocks; run it in a
// goroutine from the composition root.
func StartGaugeCollector(ctx context.Context, src StatsSource, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	UpdateGauges(ctx, src)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			UpdateGauges(ctx, src)
		}
	}
}
