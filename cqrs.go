// Package cqrs wires the parts of one aggregate type (event registry, event store, command handler,
// event publisher and, optionally, an in-memory read model) from a single configuration.
//
// The individual constructors of eventsourcing and readmodel stay available for custom wiring.
package cqrs

import (
	"context"
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventstream"
	"github.com/davidterranova/cqrs/readmodel"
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
	Stream         eventsourcing.EventStream[T]
	// Publisher is started by New when Config.Outbox is set, and runs until the ctx of New is done.
	// With Config.ManualPublisher, or without Outbox, it is stopped: start it with go Publisher.Run(ctx).
	// Calling Run on a running publisher returns at once and logs an error.
	Publisher *eventsourcing.EventStreamPublisher[T]
	// ReadModel is nil unless Config.ReadModel is set
	ReadModel *readmodel.InMemoryReadModel[T]
}

// New builds the stack of one aggregate type.
// ctx bounds the goroutine of the in-memory event stream, created when cfg provides none.
// When cfg.Outbox is set, New also starts the publisher, which runs until ctx is done, unless
// cfg.ManualPublisher is set. Without Outbox the publisher is never started. A failed New starts nothing.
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

	store := eventsourcing.NewEventStore[T](cfg.Repository, registry, cfg.UserFactory, cfg.Outbox)
	commandHandler := eventsourcing.NewCommandHandler[T](store, registry, cfg.AggregateFactory, cfg.Cache)

	// first step that starts a goroutine: a failed New leaves nothing running
	stream := cfg.EventStream
	if stream == nil {
		stream = eventstream.NewInMemoryPubSub[T](ctx, cfg.EventStreamBuffer)
	}

	stack := &Stack[T]{
		AggregateType:  aggregateType,
		Repository:     cfg.Repository,
		UserFactory:    cfg.UserFactory,
		Factory:        cfg.AggregateFactory,
		Registry:       registry,
		Store:          store,
		CommandHandler: commandHandler,
		Stream:         stream,
		Publisher: eventsourcing.NewEventStreamPublisher[T](
			cfg.Repository, registry, aggregateType, cfg.UserFactory, stream, cfg.PublisherBatchSize, cfg.PublisherBackoff,
		),
	}

	stack.ReadModel = newReadModel(stream, cfg)

	// last step, once nothing can fail: a failed New leaves no publisher running
	if cfg.Outbox && !cfg.ManualPublisher {
		stack.Publisher.Start(ctx)
	}

	return stack, nil
}

// newReadModel builds the in-memory read model that cfg.ReadModel asks for, fed from stream.
// It returns nil when cfg.ReadModel is nil.
func newReadModel[T eventsourcing.Aggregate](stream eventsourcing.EventStream[T], cfg Config[T]) *readmodel.InMemoryReadModel[T] {
	rm := cfg.ReadModel
	if rm == nil {
		return nil
	}

	deleted := rm.Deleted
	if deleted == "" {
		deleted = eventsourcing.EvtTypeNil
	}

	return readmodel.NewInMemoryReadModel[T](stream, cfg.AggregateFactory, rm.Created, deleted)
}
