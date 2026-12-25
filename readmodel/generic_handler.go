package readmodel

import (
	"context"
	"fmt"
	"sync"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

// GenericHandler is a generic read model handler
// It can be used as a base for a read model handler and should be replaced
// in favor of a more specific handler when possible to increase performances.
// Generic approach requires the read model to load the aggregate, apply the event
// and save it back to the read model.
// Specific approaches should only update needed fields in the read model
// resulting in a single update query instead of a load, some processing, and a save.
type GenericHandler[T eventsourcing.Aggregate] struct {
	mtx sync.Mutex
	// applied is the last version handled of each aggregate, deleted ones included
	applied map[uuid.UUID]int

	aggFactory     eventsourcing.AggregateFactory[T]
	evtTypeCreated eventsourcing.EventType
	evtTypeDeleted eventsourcing.EventType
	createFn       FnCreateRMAggregate[T]
	updateFn       FnUpdateRMAggregate[T]
	deleteFn       FnDeleteRMAggregate[T]
}

// FnCreateRMAggregate is a function that delegates the creation a read model aggregate
type FnCreateRMAggregate[T eventsourcing.Aggregate] func(a *T) error

// FnUpdateRMAggregate is a function that delegates the update of a read model aggregate
type FnUpdateRMAggregate[T eventsourcing.Aggregate] func(id uuid.UUID, fnRepo func(a T) (T, error)) error

// FnDeleteRMAggregate is a function that delegates the deletion of a read model aggregate
type FnDeleteRMAggregate[T eventsourcing.Aggregate] func(id uuid.UUID) error

func NewGenericHandler[T eventsourcing.Aggregate](
	aggFactory eventsourcing.AggregateFactory[T],
	evtTypeCreated eventsourcing.EventType,
	evtTypeDeleted eventsourcing.EventType,
	createFn FnCreateRMAggregate[T],
	updateFn FnUpdateRMAggregate[T],
	deleteFn FnDeleteRMAggregate[T],
) *GenericHandler[T] {
	return &GenericHandler[T]{
		applied:        make(map[uuid.UUID]int),
		aggFactory:     aggFactory,
		evtTypeCreated: evtTypeCreated,
		evtTypeDeleted: evtTypeDeleted,
		createFn:       createFn,
		updateFn:       updateFn,
		deleteFn:       deleteFn,
	}
}

// HandleEvent applies an event to the read model. An event whose version was already applied is ignored,
// so it can be delivered more than once. It is the handler of a projector.
func (rm *GenericHandler[T]) HandleEvent(_ context.Context, e eventsourcing.Event[T]) error {
	rm.mtx.Lock()
	defer rm.mtx.Unlock()

	if last, ok := rm.applied[e.AggregateId()]; ok && e.AggregateVersion() <= last {
		return nil
	}

	if err := rm.apply(e); err != nil {
		return fmt.Errorf("read model: event %s of %s %s: %w", e.EventType(), e.AggregateType(), e.AggregateId(), err)
	}
	rm.applied[e.AggregateId()] = e.AggregateVersion()

	return nil
}

func (rm *GenericHandler[T]) apply(e eventsourcing.Event[T]) error {
	switch e.EventType() {
	case rm.evtTypeCreated:
		agg := rm.aggFactory()
		if err := e.Apply(agg); err != nil {
			return fmt.Errorf("error applying event: %w", err)
		}

		return rm.createFn(agg)
	case rm.evtTypeDeleted:
		return rm.deleteFn(e.AggregateId())
	default:
		return rm.updateFn(e.AggregateId(), func(agg T) (T, error) {
			if err := e.Apply(&agg); err != nil {
				return agg, fmt.Errorf("error applying event: %w", err)
			}

			return agg, nil
		})
	}
}
