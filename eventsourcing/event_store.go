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
}

type eventStore[T Aggregate] struct {
	repo        EventRepository
	registry    EventRegistry[T]
	userFactory UserFactory
}

func NewEventStore[T Aggregate](repo EventRepository, registry EventRegistry[T], userFactory UserFactory) *eventStore[T] {
	return &eventStore[T]{
		repo:        repo,
		registry:    registry,
		userFactory: userFactory,
	}
}

func (s *eventStore[T]) Store(ctx context.Context, events ...Event[T]) error {
	internalEvents, err := toEventInternalSlice[T](events)
	if err != nil {
		return fmt.Errorf("failed to convert events to internal events: %w", err)
	}

	return s.repo.Save(ctx, internalEvents...)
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
