package eventsourcing

import (
	"context"
	"time"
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
	// Register adds consumers; each receives the events saved from then on.
	// Registering a consumer again does nothing; changing its aggregate type is an error.
	Register(ctx context.Context, consumers ...Consumer) error
	// Deliver claims the oldest pending event of an aggregate no one else is working on and passes it to handle.
	// The delivery is removed when handle succeeds. When it fails, the policy delays it or marks it failed, and
	// the later events of that aggregate wait; handle's error is returned. The result is false when nothing was due.
	Deliver(ctx context.Context, consumer string, policy RetryPolicy, handle DeliveryHandler) (bool, error)
}
