package eventsourcing

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Consumer is a named read model of one aggregate type.
type Consumer struct {
	Name          string
	AggregateType AggregateType
}

// RetryPolicy says what happens to an event its consumer fails to handle.
type RetryPolicy struct {
	// MaxAttempts is the number of failures after which the delivery is marked failed; 0 retries for ever
	MaxAttempts int
	// Backoff is the wait after the first failure, doubled after each further one
	Backoff time.Duration
	// MaxBackoff caps the wait; 0 means no cap
	MaxBackoff time.Duration
}

// Delay returns the wait before the next attempt, after attempts failures.
func (p RetryPolicy) Delay(attempts int) time.Duration {
	delay := p.Backoff
	for i := 1; i < attempts && delay > 0; i++ {
		if p.MaxBackoff > 0 && delay >= p.MaxBackoff {
			break
		}
		delay *= 2
	}
	if p.MaxBackoff > 0 && delay > p.MaxBackoff {
		return p.MaxBackoff
	}

	return delay
}

// Exhausted tells whether a delivery that failed attempts times is given up.
func (p RetryPolicy) Exhausted(attempts int) bool {
	return p.MaxAttempts > 0 && attempts >= p.MaxAttempts
}

// DeliveryHandler handles the stored form of an event.
type DeliveryHandler func(ctx context.Context, event EventInternal) error

// DeliveryQueue hands the stored events to each consumer, at least once and in version order within an aggregate.
// There is no order between aggregates.
type DeliveryQueue interface {
	ConsumerOperations
	// Register adds consumers; each receives the events saved from then on.
	// Registering a consumer again does nothing; changing its aggregate type is an error.
	Register(ctx context.Context, consumers ...Consumer) error
	// Deliver claims the oldest pending event of an aggregate no one else is working on and passes it to handle.
	// The delivery is removed when handle succeeds. When it fails, the policy delays it or marks it failed, and
	// the later events of that aggregate wait; handle's error is returned. The result is false when nothing was due.
	Deliver(ctx context.Context, consumer string, policy RetryPolicy, handle DeliveryHandler) (bool, error)
	// Requeue delivers the events of an aggregate again to every consumer of its type, including those marked
	// failed, and returns the number of events. A requeued event can be handled while a later one of the same
	// aggregate is being handled.
	Requeue(ctx context.Context, aggregateType AggregateType, aggregateId uuid.UUID) (int, error)
}

// ConsumerStats tells how far behind a consumer is.
type ConsumerStats struct {
	// Pending is the number of deliveries still to make, Failed the number given up
	Pending int
	Failed  int
	// OldestPending is how long the oldest pending delivery has been waiting
	OldestPending time.Duration
	Paused        bool
}

// ConsumerOperations operates the consumers. Except Unregister, each method returns ErrUnknownConsumer for a
// name that is not registered.
type ConsumerOperations interface {
	// Pause stops the deliveries of a consumer and returns once none is being handled; they keep being queued.
	// Calling it from a handler of that consumer never returns.
	Pause(ctx context.Context, consumer string) error
	Resume(ctx context.Context, consumer string) error
	// Backfill pauses a consumer, queues every stored event of its aggregate type in batches, then resumes it,
	// and returns the number of events. It fills a new consumer; to rebuild a read model, Pause it, empty it
	// along with the versions it recorded, then Backfill. When interrupted the consumer stays paused: call it
	// again. Run one Backfill of a consumer at a time.
	Backfill(ctx context.Context, consumer string, batchSize int) (int, error)
	// RetryFailed makes the failed deliveries due again and returns their number
	RetryFailed(ctx context.Context, consumer string) (int, error)
	Stats(ctx context.Context, consumer string) (ConsumerStats, error)
	// Unregister removes a consumer and its deliveries; an unknown name is not an error
	Unregister(ctx context.Context, consumer string) error
}
