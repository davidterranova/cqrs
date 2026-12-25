package eventrepository

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
)

var _ eventsourcing.DeliveryQueue = (*inMemoryEventRepository)(nil)

type delivery struct {
	consumer string
	event    *eventsourcing.EventInternal
	attempts int
	dueAt    time.Time
	failed   bool
}

func (r *inMemoryEventRepository) Register(_ context.Context, consumers ...eventsourcing.Consumer) error {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	for _, c := range consumers {
		if registered, ok := r.consumers[c.Name]; ok && registered != c.AggregateType {
			return fmt.Errorf("%w: %q handles %q", eventsourcing.ErrConsumerConflict, c.Name, registered)
		}
		r.consumers[c.Name] = c.AggregateType
	}

	return nil
}

// queueDeliveries is called with the lock held.
func (r *inMemoryEventRepository) queueDeliveries(event *eventsourcing.EventInternal) {
	for name, aggregateType := range r.consumers {
		if aggregateType == event.AggregateType {
			r.deliveries = append(r.deliveries, &delivery{consumer: name, event: event})
		}
	}
}

func (r *inMemoryEventRepository) Deliver(ctx context.Context, consumer string, policy eventsourcing.RetryPolicy, handle eventsourcing.DeliveryHandler) (bool, error) {
	d := r.claim(consumer)
	if d == nil {
		return false, nil
	}

	err := handle(ctx, *d.event)

	r.mtx.Lock()
	defer r.mtx.Unlock()
	delete(r.claimed, d)

	switch {
	case ctx.Err() != nil:
		return true, ctx.Err()
	case err == nil:
		r.deliveries = slices.DeleteFunc(r.deliveries, func(other *delivery) bool { return other == d })
	default:
		d.attempts++
		d.dueAt = time.Now().Add(policy.Delay(d.attempts))
		d.failed = policy.Exhausted(d.attempts)
	}

	return true, err
}

// claim takes the oldest pending event of an aggregate that is due and that no other worker holds.
func (r *inMemoryEventRepository) claim(consumer string) *delivery {
	r.mtx.Lock()
	defer r.mtx.Unlock()

	now := time.Now()
	var next *delivery
	for _, d := range r.heads(consumer) {
		if d.failed || r.claimed[d] || d.dueAt.After(now) {
			continue
		}
		if next == nil || d.dueAt.Before(next.dueAt) {
			next = d
		}
	}
	if next != nil {
		r.claimed[next] = true
	}

	return next
}

// heads returns the oldest pending delivery of each aggregate for consumer. It is called with the lock held.
func (r *inMemoryEventRepository) heads(consumer string) map[versionKey]*delivery {
	heads := make(map[versionKey]*delivery)
	for _, d := range r.deliveries {
		if d.consumer != consumer {
			continue
		}
		aggregate := versionKey{aggregateType: d.event.AggregateType, aggregateId: d.event.AggregateId}
		if head, ok := heads[aggregate]; !ok || d.event.AggregateVersion < head.event.AggregateVersion {
			heads[aggregate] = d
		}
	}

	return heads
}
