package eventsourcing

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

type EventStore[T Aggregate] interface {
	// Store events
	Store(ctx context.Context, events ...Event[T]) error
	// Load events from the given aggregate
	Load(ctx context.Context, aggregateType AggregateType, aggregateId uuid.UUID) ([]Event[T], error)
	// LoadHistory loads the stored form of the events of an aggregate, only those above afterVersion when set
	LoadHistory(ctx context.Context, aggregateType AggregateType, aggregateId uuid.UUID, afterVersion *int) ([]EventInternal, error)
	// Decode builds the events of their stored form
	Decode(history []EventInternal) ([]Event[T], error)
	// LoadUnpublished loads a batch of un published events
	LoadUnpublished(ctx context.Context, aggregateType AggregateType, batchSize int) ([]Event[T], error)
	// MarkPublished marks events as published
	MarkPublished(ctx context.Context, events ...Event[T]) error
	// RepublishEvents republishes events so they can be consumed again
	RepublishEvents(ctx context.Context, events ...Event[T]) error
}

type eventStore[T Aggregate] struct {
	repo        EventRepository
	registry    EventRegistry[T]
	userFactory UserFactory
	withOutbox  bool
}

func NewEventStore[T Aggregate](repo EventRepository, registry EventRegistry[T], userFactory UserFactory, withOutbox bool) *eventStore[T] {
	return &eventStore[T]{
		repo:        repo,
		registry:    registry,
		userFactory: userFactory,
		withOutbox:  withOutbox,
	}
}

func (s *eventStore[T]) Store(ctx context.Context, events ...Event[T]) error {
	internalEvents, err := toEventInternalSlice[T](events)
	if err != nil {
		return fmt.Errorf("failed to convert events to internal events: %w", err)
	}

	return s.repo.Save(ctx, s.withOutbox, internalEvents...)
}

func (s *eventStore[T]) Load(ctx context.Context, aggregateType AggregateType, aggregateId uuid.UUID) ([]Event[T], error) {
	history, err := s.LoadHistory(ctx, aggregateType, aggregateId, nil)
	if err != nil {
		return nil, err
	}

	return s.Decode(history)
}

func (s *eventStore[T]) LoadHistory(ctx context.Context, aggregateType AggregateType, aggregateId uuid.UUID, afterVersion *int) ([]EventInternal, error) {
	options := []EventQueryOption{
		EventQueryWithAggregateType(aggregateType),
		EventQueryWithAggregateId(aggregateId),
	}
	if afterVersion != nil {
		options = append(options, EventQueryWithAfterVersion(*afterVersion))
	}

	history, err := s.repo.Get(ctx, NewEventQuery(options...))
	if err != nil {
		return nil, fmt.Errorf("failed to load events from repository: %w", err)
	}

	return history, nil
}

func (s *eventStore[T]) Decode(history []EventInternal) ([]Event[T], error) {
	events, err := FromEventInternalSlice[T](history, s.registry, s.userFactory)
	if err != nil {
		return nil, fmt.Errorf("failed to convert internal events to events: %w", err)
	}

	return events, nil
}

func (s *eventStore[T]) LoadUnpublished(ctx context.Context, aggregateType AggregateType, batchSize int) ([]Event[T], error) {
	internalEvents, err := s.repo.GetUnpublished(ctx, aggregateType, batchSize)
	if err != nil {
		return nil, fmt.Errorf("failed to load unpublished events from repository: %w", err)
	}

	events, err := FromEventInternalSlice[T](internalEvents, s.registry, s.userFactory)
	if err != nil {
		return nil, fmt.Errorf("failed to convert internal events to events: %w", err)
	}

	return events, nil
}

func (s *eventStore[T]) MarkPublished(ctx context.Context, events ...Event[T]) error {
	internalEvents, err := toEventInternalSlice[T](events)
	if err != nil {
		return fmt.Errorf("failed to convert events to internal events: %w", err)
	}

	return s.repo.MarkAs(ctx, true, internalEvents...)
}

func (s *eventStore[T]) RepublishEvents(ctx context.Context, events ...Event[T]) error {
	internalEvents, err := toEventInternalSlice[T](events)
	if err != nil {
		return fmt.Errorf("failed to convert events to internal events: %w", err)
	}

	return s.repo.MarkAs(ctx, false, internalEvents...)
}
