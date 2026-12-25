package eventrepository

import (
	"context"
	"fmt"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Workers share a lock per consumer while they handle a delivery, and Pause takes it alone: it returns once
// they are done, and new ones queue behind it.
const (
	lockConsumerShared = "SELECT pg_advisory_xact_lock_shared(hashtextextended(?, 0))"
	lockConsumerAlone  = "SELECT pg_advisory_xact_lock(hashtextextended(?, 0))"
)

func (r pgEventRepository) consumerLockKey(consumer string) string {
	return r.schema + "/" + consumer
}

func (r pgEventRepository) Pause(ctx context.Context, consumer string) error {
	return r.inSchema(ctx, func(tx *gorm.DB) error {
		if err := tx.Exec(lockConsumerAlone, r.consumerLockKey(consumer)).Error; err != nil {
			return fmt.Errorf("lock consumer %q: %w", consumer, err)
		}

		return setPaused(tx, consumer, true)
	})
}

func (r pgEventRepository) Resume(ctx context.Context, consumer string) error {
	return r.inSchema(ctx, func(tx *gorm.DB) error {
		return setPaused(tx, consumer, false)
	})
}

func setPaused(tx *gorm.DB, consumer string, paused bool) error {
	res := tx.Exec("UPDATE events_consumers SET paused = ? WHERE name = ?", paused, consumer)
	if res.Error != nil {
		return fmt.Errorf("pause or resume consumer %q: %w", consumer, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("%w: %q", eventsourcing.ErrUnknownConsumer, consumer)
	}

	return nil
}

// backfillQuery queues the next batch of events of an aggregate type, in id order, and resets those still queued.
const backfillQuery = `WITH batch AS (
		SELECT event_id, aggregate_type, aggregate_id, aggregate_version FROM events
		WHERE aggregate_type = ? AND event_id > ? ORDER BY event_id LIMIT ?
	), queued AS (
		INSERT INTO events_deliveries (consumer, event_id, aggregate_type, aggregate_id, aggregate_version)
		SELECT ?, batch.* FROM batch
		ON CONFLICT (consumer, event_id) DO UPDATE
		SET attempts = 0, next_attempt_at = now(), queued_at = now(), failed_at = NULL, last_error = NULL
	)
	SELECT event_id AS last, (SELECT count(*) FROM batch) AS count FROM batch ORDER BY event_id DESC LIMIT 1`

type batch struct {
	Last  uuid.UUID
	Count int
}

func (r pgEventRepository) Backfill(ctx context.Context, consumer string, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, fmt.Errorf("%w: batch size must be above 0", eventsourcing.ErrInvalidConfig)
	}
	if err := r.Pause(ctx, consumer); err != nil {
		return 0, err
	}

	var total int
	last := uuid.Nil
	for {
		var next batch
		err := r.inSchema(ctx, func(tx *gorm.DB) error {
			aggregateType, err := registeredType(tx, consumer)
			if err != nil {
				return err
			}

			return tx.Raw(backfillQuery, aggregateType, last, batchSize, consumer).Scan(&next).Error
		})
		if err != nil {
			return total, fmt.Errorf("backfill consumer %q, which stays paused: %w", consumer, err)
		}
		total, last = total+next.Count, next.Last
		if next.Count < batchSize {
			break
		}
	}

	return total, r.Resume(ctx, consumer)
}

func (r pgEventRepository) RetryFailed(ctx context.Context, consumer string) (int, error) {
	var count int64
	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		if err := requireConsumer(tx, consumer); err != nil {
			return err
		}
		res := tx.Exec(`UPDATE events_deliveries SET attempts = 0, next_attempt_at = now(), failed_at = NULL
			WHERE consumer = ? AND failed_at IS NOT NULL`, consumer)
		count = res.RowsAffected

		return res.Error
	})
	if err != nil {
		return 0, fmt.Errorf("retry the failed deliveries of %q: %w", consumer, err)
	}

	return int(count), nil
}

func requireConsumer(tx *gorm.DB, consumer string) error {
	registered, err := registeredType(tx, consumer)
	if err != nil {
		return err
	}
	if registered == "" {
		return fmt.Errorf("%w: %q", eventsourcing.ErrUnknownConsumer, consumer)
	}

	return nil
}

type pgStats struct {
	Pending       int
	Failed        int
	OldestSeconds float64
	Paused        bool
}

func (r pgEventRepository) Stats(ctx context.Context, consumer string) (eventsourcing.ConsumerStats, error) {
	var stats pgStats
	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		if err := requireConsumer(tx, consumer); err != nil {
			return err
		}

		return tx.Raw(`SELECT
				count(d.event_id) FILTER (WHERE d.failed_at IS NULL) AS pending,
				count(d.event_id) FILTER (WHERE d.failed_at IS NOT NULL) AS failed,
				coalesce(extract(epoch FROM now() - min(d.queued_at) FILTER (WHERE d.failed_at IS NULL)), 0) AS oldest_seconds,
				c.paused
			FROM events_consumers c LEFT JOIN events_deliveries d ON d.consumer = c.name
			WHERE c.name = ? GROUP BY c.name`, consumer).Scan(&stats).Error
	})
	if err != nil {
		return eventsourcing.ConsumerStats{}, fmt.Errorf("stats of consumer %q: %w", consumer, err)
	}

	return eventsourcing.ConsumerStats{
		Pending:       stats.Pending,
		Failed:        stats.Failed,
		OldestPending: time.Duration(stats.OldestSeconds * float64(time.Second)),
		Paused:        stats.Paused,
	}, nil
}

func (r pgEventRepository) Unregister(ctx context.Context, consumer string) error {
	return r.inSchema(ctx, func(tx *gorm.DB) error {
		return tx.Exec("DELETE FROM events_consumers WHERE name = ?", consumer).Error
	})
}
