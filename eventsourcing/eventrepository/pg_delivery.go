package eventrepository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var _ eventsourcing.DeliveryQueue = (*pgEventRepository)(nil)

// Register adds consumers. It waits for the writes in flight, so that every event saved after it returns
// is delivered.
func (r pgEventRepository) Register(ctx context.Context, consumers ...eventsourcing.Consumer) error {
	return r.inSchema(ctx, func(tx *gorm.DB) error {
		for _, consumer := range consumers {
			if err := register(tx, consumer); err != nil {
				return err
			}
		}

		return nil
	})
}

func register(tx *gorm.DB, consumer eventsourcing.Consumer) error {
	registered, err := registeredType(tx, consumer.Name)
	if err != nil {
		return err
	}

	// only a new consumer takes the lock that holds the writers back
	if registered == "" {
		err = tx.Exec("INSERT INTO events_consumers (name, aggregate_type) VALUES (?, ?) ON CONFLICT (name) DO NOTHING",
			consumer.Name, consumer.AggregateType).Error
		if err != nil {
			return fmt.Errorf("register consumer %q: %w", consumer.Name, err)
		}
		if registered, err = registeredType(tx, consumer.Name); err != nil {
			return err
		}
	}

	if registered != consumer.AggregateType {
		return fmt.Errorf("%w: %q handles %q", eventsourcing.ErrConsumerConflict, consumer.Name, registered)
	}

	return nil
}

func registeredType(tx *gorm.DB, name string) (eventsourcing.AggregateType, error) {
	var types []string
	err := tx.Raw("SELECT aggregate_type FROM events_consumers WHERE name = ?", name).Scan(&types).Error
	if err != nil {
		return "", fmt.Errorf("look up consumer %q: %w", name, err)
	}
	if len(types) == 0 {
		return "", nil
	}

	return eventsourcing.AggregateType(types[0]), nil
}

// queueDeliveries adds a delivery of each event for each consumer of its aggregate type, in the transaction of
// the events. Writers share the lock on the consumers: they do not wait for each other, only for a registration.
func queueDeliveries(tx *gorm.DB, events []eventsourcing.EventInternal) error {
	if err := tx.Exec("LOCK TABLE events_consumers IN SHARE MODE").Error; err != nil {
		return fmt.Errorf("lock the consumers: %w", err)
	}

	ids := make([]uuid.UUID, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.EventId)
	}

	err := tx.Exec(`INSERT INTO events_deliveries (consumer, event_id, aggregate_type, aggregate_id, aggregate_version)
		SELECT c.name, e.event_id, e.aggregate_type, e.aggregate_id, e.aggregate_version
		FROM events e JOIN events_consumers c ON c.aggregate_type = e.aggregate_type
		WHERE e.event_id IN ?`, ids).Error
	if err != nil {
		return fmt.Errorf("queue the deliveries: %w", err)
	}

	return nil
}

// Requeue adds the deliveries of an aggregate again, and resets those still there.
func (r pgEventRepository) Requeue(ctx context.Context, aggregateType eventsourcing.AggregateType, aggregateId uuid.UUID) (int, error) {
	var count int64
	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		err := tx.Model(&pgEvent{}).Where("aggregate_type = ? AND aggregate_id = ?", aggregateType, aggregateId).Count(&count).Error
		if err != nil {
			return fmt.Errorf("count the events: %w", err)
		}

		err = tx.Exec(`INSERT INTO events_deliveries (consumer, event_id, aggregate_type, aggregate_id, aggregate_version)
			SELECT c.name, e.event_id, e.aggregate_type, e.aggregate_id, e.aggregate_version
			FROM events e JOIN events_consumers c ON c.aggregate_type = e.aggregate_type
			WHERE e.aggregate_type = ? AND e.aggregate_id = ?
			ON CONFLICT (consumer, event_id) DO UPDATE
			SET attempts = 0, next_attempt_at = now(), queued_at = now(), failed_at = NULL, last_error = NULL`, aggregateType, aggregateId).Error
		if err != nil {
			return fmt.Errorf("queue the deliveries: %w", err)
		}

		return nil
	})
	if err != nil {
		return 0, err
	}

	return int(count), nil
}

// claimQuery locks the oldest pending event of an aggregate that is due and that no other worker holds.
// A later event of an aggregate is never claimable while an earlier one is still there, locked or failed.
const claimQuery = `SELECT d.event_id, d.attempts FROM events_deliveries d
	WHERE d.consumer = ? AND d.failed_at IS NULL AND d.next_attempt_at <= now()
	AND NOT EXISTS (SELECT 1 FROM events_consumers c WHERE c.name = d.consumer AND c.paused)
	AND NOT EXISTS (
		SELECT 1 FROM events_deliveries p
		WHERE p.consumer = d.consumer AND p.aggregate_type = d.aggregate_type AND p.aggregate_id = d.aggregate_id
		AND p.aggregate_version < d.aggregate_version
	)
	ORDER BY d.next_attempt_at, d.aggregate_version
	LIMIT 1
	FOR UPDATE OF d SKIP LOCKED`

type claim struct {
	EventId  uuid.UUID
	Attempts int
}

// Deliver holds the claim in a transaction while handle runs: a worker that dies releases it.
func (r pgEventRepository) Deliver(ctx context.Context, consumer string, policy eventsourcing.RetryPolicy, handle eventsourcing.DeliveryHandler) (bool, error) {
	var found bool
	var handleErr error

	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		if err := tx.Exec(lockConsumerShared, r.consumerLockKey(consumer)).Error; err != nil {
			return fmt.Errorf("lock consumer %q: %w", consumer, err)
		}

		var claims []claim
		if err := tx.Raw(claimQuery, consumer).Scan(&claims).Error; err != nil {
			return fmt.Errorf("claim a delivery: %w", err)
		}
		if len(claims) == 0 {
			return nil
		}
		found = true

		var event pgEvent
		if err := tx.Where("event_id = ?", claims[0].EventId).Take(&event).Error; err != nil {
			return fmt.Errorf("load event %s: %w", claims[0].EventId, err)
		}

		handleErr = handle(ctx, fromPgEvent(event))
		// an interrupted worker says nothing about the event: the claim is released as it was
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return settle(tx, consumer, claims[0], policy, handleErr)
	})
	if err != nil {
		return found, errors.Join(handleErr, err)
	}

	return found, handleErr
}

// settle removes a handled delivery, or records the failure.
func settle(tx *gorm.DB, consumer string, c claim, policy eventsourcing.RetryPolicy, handleErr error) error {
	if handleErr == nil {
		err := tx.Exec("DELETE FROM events_deliveries WHERE consumer = ? AND event_id = ?", consumer, c.EventId).Error
		if err != nil {
			return fmt.Errorf("remove delivery of event %s: %w", c.EventId, err)
		}

		return nil
	}

	attempts := c.Attempts + 1
	delay := float64(policy.Delay(attempts)) / float64(time.Second)
	err := tx.Exec(`UPDATE events_deliveries SET attempts = ?, last_error = ?,
		next_attempt_at = clock_timestamp() + make_interval(secs => ?),
		failed_at = CASE WHEN ? THEN clock_timestamp() END
		WHERE consumer = ? AND event_id = ?`,
		attempts, handleErr.Error(), delay, policy.Exhausted(attempts), consumer, c.EventId).Error
	if err != nil {
		return fmt.Errorf("record the failure of event %s: %w", c.EventId, err)
	}

	return nil
}
