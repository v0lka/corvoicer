package sqlite

import (
	"context"
	"log/slog"
	"time"
)

// CleanupStats summarizes one cleanup pass: the rows each step deleted and
// whether a step failed (1) or succeeded (0). The composition root forwards
// it to the corvoicer_cleanup_deleted_total / corvoicer_cleanup_errors_total
// metrics.
type CleanupStats struct {
	DeletedRooms    int64
	DeletedMessages int64
	RoomErrors      int64
	MessageErrors   int64
}

type CleanupRunner struct {
	rooms    *RoomRepo
	messages *MessageRepo
}

func NewCleanupRunner(rooms *RoomRepo, messages *MessageRepo) *CleanupRunner {
	return &CleanupRunner{rooms: rooms, messages: messages}
}

func (c *CleanupRunner) RunOnce(ctx context.Context, retentionDays int) CleanupStats {
	stats := CleanupStats{}

	expired, err := c.rooms.DeleteExpired(ctx)
	if err != nil {
		stats.RoomErrors = 1
		slog.Error("cleanup: delete expired rooms", "error", err)
	} else {
		stats.DeletedRooms = expired
		if expired > 0 {
			slog.Info("cleanup: deleted expired rooms", "count", expired)
		}
	}

	deleted, err := c.messages.DeleteExpired(ctx, retentionDays)
	if err != nil {
		stats.MessageErrors = 1
		slog.Error("cleanup: delete expired messages", "error", err)
	} else {
		stats.DeletedMessages = deleted
		if deleted > 0 {
			slog.Info("cleanup: deleted expired messages", "count", deleted)
		}
	}

	return stats
}

// Start runs RunOnce every interval until ctx is done, handing each pass's
// stats to reporter (a nil reporter is allowed and skips reporting).
func (c *CleanupRunner) Start(ctx context.Context, interval time.Duration, retentionDays int, reporter func(CleanupStats)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.Info("cleanup: stopped")
			return
		case <-ticker.C:
			stats := c.RunOnce(ctx, retentionDays)
			if reporter != nil {
				reporter(stats)
			}
		}
	}
}
