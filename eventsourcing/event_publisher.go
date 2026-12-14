package eventsourcing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/rs/zerolog/log"
)

type EventStreamPublisher[T Aggregate] struct {
	eventRepo     EventRepository
	stream        Publisher[T]
	eventRegistry EventRegistry[T]
	aggregateType AggregateType
	userFactory   UserFactory
	batchSize     int
	backoff       bool
	running       atomic.Bool
}

func NewEventStreamPublisher[T Aggregate](eventRepo EventRepository, eventRegistry EventRegistry[T], aggregateType AggregateType, userFactory UserFactory, stream Publisher[T], batchSize int, backoff bool) *EventStreamPublisher[T] {
	return &EventStreamPublisher[T]{
		eventRepo:     eventRepo,
		eventRegistry: eventRegistry,
		aggregateType: aggregateType,
		userFactory:   userFactory,
		stream:        stream,
		batchSize:     batchSize,
		backoff:       backoff,
	}
}

// Running reports whether a publishing loop is running.
func (p *EventStreamPublisher[T]) Running() bool {
	return p.running.Load()
}

// Start runs the publishing loop in a goroutine, until ctx is done.
// The loop is claimed before Start returns, so Running is true on return unless another loop already runs;
// in that case Start logs an error and does nothing.
func (p *EventStreamPublisher[T]) Start(ctx context.Context) {
	if !p.claim() {
		return
	}

	go p.loop(ctx)
}

// Run publishes until ctx is done. A publisher runs at most one loop at a time:
// when one already runs (started by Start or by another call to Run), Run logs an error and returns at once.
func (p *EventStreamPublisher[T]) Run(ctx context.Context) {
	if !p.claim() {
		return
	}

	p.loop(ctx)
}

// claim takes the right to run the loop; it logs an error and returns false when a loop already runs.
func (p *EventStreamPublisher[T]) claim() bool {
	if !p.running.CompareAndSwap(false, true) {
		log.Error().
			Str("aggregate_type", string(p.aggregateType)).
			Msg("event publisher: already running, not starting a second loop")

		return false
	}

	return true
}

func (p *EventStreamPublisher[T]) loop(ctx context.Context) {
	defer p.running.Store(false)

	log.Debug().Str("aggregate_type", string(p.aggregateType)).Msg("event publisher: started")
	defer log.Debug().Str("aggregate_type", string(p.aggregateType)).Msg("event publisher: stopped")

	var b backoff.BackOff
	if !p.backoff {
		b = backoff.NewConstantBackOff(0 * time.Millisecond)
		log.Ctx(ctx).
			Warn().
			Msg("event publisher: backoff disabled")
	} else {
		b = backoff.WithMaxRetries(
			backoff.WithContext(
				backoff.NewExponentialBackOff(),
				ctx,
			),
			5,
		)
		log.Ctx(ctx).
			Debug().
			Int("max_retries", 5).
			Msg("event publisher: explonential backoff enabled")
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
			_ = backoff.Retry(func() error {
				nb, err := p.processBatch(ctx)
				if err != nil {
					//! WARN: errors are not properly propagated and logged
					log.Ctx(ctx).Error().Err(err).Msg("event publisher: failed to process batch")
					return err
				}

				if nb == 0 {
					return errors.New("no events to publish")
				}

				return nil
			}, b)
		}
	}
}

func (p *EventStreamPublisher[T]) processBatch(ctx context.Context) (int, error) {
	internalEvents, err := p.eventRepo.GetUnpublished(ctx, p.aggregateType, p.batchSize)
	if err != nil {
		return -1, err
	}

	if len(internalEvents) == 0 {
		return 0, nil
	}

	events, err := FromEventInternalSlice[T](internalEvents, p.eventRegistry, p.userFactory)
	if err != nil {
		fmt.Fprintf(os.Stderr, "event publisher: failed to convert internal events to events: (%p) %v\n", p.eventRegistry, err)
		return -1, fmt.Errorf("event publisher: failed to convert internal events to events: %w", err)
	}

	err = p.stream.Publish(events...)
	if err != nil {
		return -1, err
	}

	err = p.eventRepo.MarkAs(ctx, Published, internalEvents...)
	if err != nil {
		return -1, err
	}

	return len(events), nil
}
