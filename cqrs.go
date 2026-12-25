// Package cqrs wires the parts of one aggregate type (event registry, event store, command handler,
// and, optionally, an in-memory read model and its projector) from a single configuration.
//
// The individual constructors of eventsourcing and readmodel stay available for custom wiring.
package cqrs

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/readmodel"
)

const (
	defaultPollEvery  = 100 * time.Millisecond
	defaultBackoff    = 100 * time.Millisecond
	defaultMaxBackoff = time.Minute
)

// Stack is everything built for one aggregate type.
type Stack[T eventsourcing.Aggregate] struct {
	AggregateType  eventsourcing.AggregateType
	Repository     eventsourcing.EventRepository
	UserFactory    eventsourcing.UserFactory
	Factory        eventsourcing.AggregateFactory[T]
	Registry       eventsourcing.EventRegistry[T]
	Store          eventsourcing.EventStore[T]
	CommandHandler eventsourcing.InternalCommandHandler[T]
	// ReadModel and Projector are nil unless Config.ReadModel is set. New starts the projector, which runs until
	// the ctx of New is done. Other read models use eventsourcing.NewProjector with Repository.
	ReadModel *readmodel.InMemoryReadModel[T]
	Projector *eventsourcing.Projector[T]
}

// New builds the stack of one aggregate type.
// When cfg.ReadModel is set, New fills the read model from the stored events and starts its projector, which
// runs until ctx is done. A failed New starts nothing.
// An invalid configuration returns an error wrapping eventsourcing.ErrInvalidConfig that names the field;
// a duplicate event registration returns an error wrapping eventsourcing.ErrEventAlreadyRegistered.
func New[T eventsourcing.Aggregate](ctx context.Context, cfg Config[T]) (*Stack[T], error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	if cfg.UserFactory == nil {
		cfg.UserFactory = eventsourcing.UUIDUserFactory
	}

	sample := cfg.AggregateFactory()
	if sample == nil {
		return nil, invalid("AggregateFactory returned nil")
	}
	aggregateType := (*sample).AggregateType()

	registry := eventsourcing.NewEventRegistry[T]()
	for _, e := range cfg.Events {
		if err := registry.Register(e.Type, e.Sample); err != nil {
			return nil, fmt.Errorf("failed to register event %s: %w", e.Type, err)
		}
	}

	store := eventsourcing.NewEventStore[T](cfg.Repository, registry, cfg.UserFactory)
	stack := &Stack[T]{
		AggregateType:  aggregateType,
		Repository:     cfg.Repository,
		UserFactory:    cfg.UserFactory,
		Factory:        cfg.AggregateFactory,
		Registry:       registry,
		Store:          store,
		CommandHandler: eventsourcing.NewCommandHandler[T](store, registry, cfg.AggregateFactory, cfg.Cache),
	}

	// last step: it is the only one that starts a goroutine
	if cfg.ReadModel != nil {
		if err := stack.startReadModel(ctx, *cfg.ReadModel); err != nil {
			return nil, err
		}
	}

	return stack, nil
}

// startReadModel registers the projector before reading the stored events, so an event saved in between is
// delivered; the read model ignores the versions it already applied.
func (s *Stack[T]) startReadModel(ctx context.Context, cfg ReadModelConfig) error {
	deleted := cfg.Deleted
	if deleted == "" {
		deleted = eventsourcing.EvtTypeNil
	}
	consumer := cfg.Consumer
	if consumer == "" {
		consumer = string(s.AggregateType) + "-read-model"
	}
	pollEvery := cfg.PollEvery
	if pollEvery == 0 {
		pollEvery = defaultPollEvery
	}
	retry := cfg.Retry
	if retry == (eventsourcing.RetryPolicy{}) {
		retry = eventsourcing.RetryPolicy{Backoff: defaultBackoff, MaxBackoff: defaultMaxBackoff}
	}

	rm := readmodel.NewInMemoryReadModel[T](s.Factory, cfg.Created, deleted)
	projector, err := eventsourcing.NewProjector(ctx, eventsourcing.ProjectorConfig[T]{
		Queue:       s.Repository,
		Consumer:    eventsourcing.Consumer{Name: consumer, AggregateType: s.AggregateType},
		Registry:    s.Registry,
		UserFactory: s.UserFactory,
		Handle:      rm.HandleEvent,
		Retry:       retry,
		PollEvery:   pollEvery,
	})
	if err != nil {
		return err
	}
	if err := s.replay(ctx, rm); err != nil {
		return fmt.Errorf("failed to fill the read model: %w", err)
	}

	s.ReadModel, s.Projector = rm, projector
	go projector.Run(ctx)

	return nil
}

// replay applies the stored events of the aggregate type to rm.
func (s *Stack[T]) replay(ctx context.Context, rm *readmodel.InMemoryReadModel[T]) error {
	history, err := s.Repository.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateType(s.AggregateType)))
	if err != nil {
		return err
	}
	// only the order within an aggregate matters
	slices.SortStableFunc(history, func(a, b eventsourcing.EventInternal) int { return a.AggregateVersion - b.AggregateVersion })

	events, err := s.Store.Decode(history)
	if err != nil {
		return err
	}
	for _, event := range events {
		if err := rm.HandleEvent(ctx, event); err != nil {
			return err
		}
	}

	return nil
}
