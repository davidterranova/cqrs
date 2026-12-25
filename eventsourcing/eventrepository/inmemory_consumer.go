package eventrepository

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
)

func (r *inMemoryEventRepository) Pause(_ context.Context, consumer string) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	if err := r.requireConsumer(consumer); err != nil {
		return err
	}
	r.paused[consumer] = true
	for r.handling(consumer) {
		r.released.Wait()
	}

	return nil
}

// handling tells whether a delivery of consumer is being handled. It is called with the lock held.
func (r *inMemoryEventRepository) handling(consumer string) bool {
	for d := range r.claimed {
		if d.consumer == consumer {
			return true
		}
	}

	return false
}

func (r *inMemoryEventRepository) Resume(_ context.Context, consumer string) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	if err := r.requireConsumer(consumer); err != nil {
		return err
	}
	delete(r.paused, consumer)

	return nil
}

// Backfill queues everything at once: there is no transaction to keep small in memory.
func (r *inMemoryEventRepository) Backfill(ctx context.Context, consumer string, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, fmt.Errorf("%w: batch size must be above 0", eventsourcing.ErrInvalidConfig)
	}
	if err := r.Pause(ctx, consumer); err != nil {
		return 0, err
	}

	return r.queueHistory(consumer), r.Resume(ctx, consumer)
}

func (r *inMemoryEventRepository) queueHistory(consumer string) int {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	// the consumer is paused, so none of its deliveries is being handled: they are all replaced
	r.deliveries = slices.DeleteFunc(r.deliveries, func(d *delivery) bool { return d.consumer == consumer })
	var count int
	for _, event := range r.events {
		if event.AggregateType == r.consumers[consumer] {
			r.deliveries = append(r.deliveries, newDelivery(consumer, event))
			count++
		}
	}

	return count
}

func (r *inMemoryEventRepository) RetryFailed(_ context.Context, consumer string) (int, error) {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	if err := r.requireConsumer(consumer); err != nil {
		return 0, err
	}
	var count int
	for _, d := range r.deliveries {
		if d.consumer == consumer && d.failed {
			d.attempts, d.dueAt, d.failed = 0, time.Time{}, false
			count++
		}
	}

	return count, nil
}

func (r *inMemoryEventRepository) Stats(_ context.Context, consumer string) (eventsourcing.ConsumerStats, error) {
	r.mtx.RLock()
	defer r.mtx.RUnlock()

	if err := r.requireConsumer(consumer); err != nil {
		return eventsourcing.ConsumerStats{}, err
	}
	stats := eventsourcing.ConsumerStats{Paused: r.paused[consumer]}
	for _, d := range r.deliveries {
		switch {
		case d.consumer != consumer:
		case d.failed:
			stats.Failed++
		default:
			stats.Pending++
			stats.OldestPending = max(stats.OldestPending, time.Since(d.queuedAt))
		}
	}

	return stats, nil
}

func (r *inMemoryEventRepository) Unregister(_ context.Context, consumer string) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	delete(r.consumers, consumer)
	delete(r.paused, consumer)
	r.deliveries = slices.DeleteFunc(r.deliveries, func(d *delivery) bool { return d.consumer == consumer })

	return nil
}

// requireConsumer is called with the lock held.
func (r *inMemoryEventRepository) requireConsumer(consumer string) error {
	if _, ok := r.consumers[consumer]; !ok {
		return fmt.Errorf("%w: %q", eventsourcing.ErrUnknownConsumer, consumer)
	}

	return nil
}
