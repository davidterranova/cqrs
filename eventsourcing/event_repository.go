package eventsourcing

import (
	"context"

	"github.com/google/uuid"
)

// EventRepository stores the events and queues their deliveries to the consumers.
type EventRepository interface {
	DeliveryQueue
	// Save stores the events, and one delivery of each for each consumer of its aggregate type, in one transaction
	Save(ctx context.Context, events ...EventInternal) error
	Get(ctx context.Context, filter EventQuery) ([]EventInternal, error)
}

type EventQuery interface {
	AggregateId() *uuid.UUID
	AggregateType() *AggregateType
	EventType() *EventType
	IssuedBy() User
	Limit() *int
	OrderBy() (*string, *string)
	GroupBy() *string
	UpToVersion() *int
	AfterVersion() *int
}
