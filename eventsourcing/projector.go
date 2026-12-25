package eventsourcing

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

// Projector feeds a read model with the deliveries of one consumer. Several projectors of one consumer,
// in one process or many, share the work.
type Projector[T Aggregate] struct {
	queue       DeliveryQueue
	consumer    Consumer
	registry    EventRegistry[T]
	userFactory UserFactory
	handle      func(ctx context.Context, event Event[T]) error
	policy      RetryPolicy
	pollEvery   time.Duration
}

// ProjectorConfig is the configuration of a Projector; every field is required.
type ProjectorConfig[T Aggregate] struct {
	Queue       DeliveryQueue
	Consumer    Consumer
	Registry    EventRegistry[T]
	UserFactory UserFactory
	// Handle updates the read model. An event can be handled more than once: record the version applied to each
	// aggregate in the same transaction as the update, and ignore the ones already there.
	Handle func(ctx context.Context, event Event[T]) error
	Retry  RetryPolicy
	// PollEvery is the wait when nothing is due
	PollEvery time.Duration
}

// NewProjector registers the consumer and returns its projector, to be started with Run.
func NewProjector[T Aggregate](ctx context.Context, cfg ProjectorConfig[T]) (*Projector[T], error) {
	if cfg.Queue == nil || cfg.Registry == nil || cfg.UserFactory == nil || cfg.Handle == nil {
		return nil, fmt.Errorf("%w: Queue, Registry, UserFactory and Handle are required", ErrInvalidConfig)
	}
	if cfg.Consumer.Name == "" || cfg.Consumer.AggregateType == "" || cfg.PollEvery <= 0 {
		return nil, fmt.Errorf("%w: Consumer and PollEvery are required", ErrInvalidConfig)
	}
	if err := cfg.Queue.Register(ctx, cfg.Consumer); err != nil {
		return nil, fmt.Errorf("failed to register consumer %q: %w", cfg.Consumer.Name, err)
	}

	return &Projector[T]{
		queue:       cfg.Queue,
		consumer:    cfg.Consumer,
		registry:    cfg.Registry,
		userFactory: cfg.UserFactory,
		handle:      cfg.Handle,
		policy:      cfg.Retry,
		pollEvery:   cfg.PollEvery,
	}, nil
}

// Run delivers events until ctx is done.
func (p *Projector[T]) Run(ctx context.Context) {
	for ctx.Err() == nil {
		found, err := p.queue.Deliver(ctx, p.consumer.Name, p.policy, p.project)
		if err != nil && ctx.Err() == nil {
			log.Ctx(ctx).Error().Err(err).Str("consumer", p.consumer.Name).Msg("projector: delivery failed")
		}
		if found && err == nil {
			continue
		}

		select {
		case <-ctx.Done():
		case <-time.After(p.pollEvery):
		}
	}
}

func (p *Projector[T]) project(ctx context.Context, stored EventInternal) error {
	events, err := FromEventInternalSlice[T]([]EventInternal{stored}, p.registry, p.userFactory)
	if err != nil {
		return fmt.Errorf("failed to decode event %s: %w", stored.EventId, err)
	}

	return p.handle(ctx, events[0])
}
