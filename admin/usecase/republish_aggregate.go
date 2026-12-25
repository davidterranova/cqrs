package usecase

import (
	"context"
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

type RepublishAggregateHandler[T eventsourcing.Aggregate] struct {
	queue         eventsourcing.DeliveryQueue
	aggregateType eventsourcing.AggregateType
}

func NewRepublishAggregateHandler[T eventsourcing.Aggregate](queue eventsourcing.DeliveryQueue, aggregateType eventsourcing.AggregateType) *RepublishAggregateHandler[T] {
	return &RepublishAggregateHandler[T]{
		queue:         queue,
		aggregateType: aggregateType,
	}
}

func (h *RepublishAggregateHandler[T]) Handle(ctx context.Context, aggregateId uuid.UUID) (int, error) {
	count, err := h.queue.Requeue(ctx, h.aggregateType, aggregateId)
	if err != nil {
		return 0, fmt.Errorf("republishAggregateHandler: failed to requeue aggregate events: %w", err)
	}

	return count, nil
}
