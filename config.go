package cqrs

import (
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
)

// EventRegistration registers one event type with the Go type of its sample.
type EventRegistration[T eventsourcing.Aggregate] struct {
	Type eventsourcing.EventType
	// Sample is a pointer to the event, for example &EvtGroupCreated{}. Only its type is used.
	Sample eventsourcing.Event[T]
}

// ReadModelConfig asks for an in-memory read model, fed from the event stream.
type ReadModelConfig struct {
	// Created is the event type that creates an aggregate in the read model (required)
	Created eventsourcing.EventType
	// Deleted is the event type that deletes an aggregate from the read model (optional)
	Deleted eventsourcing.EventType
}

// Config is the configuration of the stack of one aggregate type.
type Config[T eventsourcing.Aggregate] struct {
	// Repository stores the events (required)
	Repository eventsourcing.EventRepository
	// UserFactory creates the users of the stored events; when nil, eventsourcing.UUIDUserFactory is used,
	// which fails to load events whose issuer is not a UUID
	UserFactory eventsourcing.UserFactory
	// AggregateFactory creates an empty aggregate; the aggregate type is taken from it (required)
	AggregateFactory eventsourcing.AggregateFactory[T]

	// Events are the events of the aggregate
	Events []EventRegistration[T]

	// Outbox stores the events with an outbox, for the publisher to publish them
	Outbox bool
	// Cache configures the cache of the command handler; its zero value is an unlimited cache with no TTL
	Cache eventsourcing.CacheOption

	// PublisherBatchSize is the number of events the publisher reads at once; it must be above 0 with the outbox
	PublisherBatchSize int
	// PublisherBackoff turns the backoff of the publisher on
	PublisherBackoff bool
	// ManualPublisher leaves the publisher stopped, so the application starts Stack.Publisher itself.
	// By default, New starts the publisher when Outbox is set. It has no effect without Outbox.
	ManualPublisher bool

	// EventStream receives the published events; when nil, an in-memory event stream is created
	EventStream eventsourcing.EventStream[T]
	// EventStreamBuffer is the buffer size of the created in-memory event stream
	EventStreamBuffer int

	// ReadModel asks for an in-memory read model; it needs the outbox
	ReadModel *ReadModelConfig
}

// validate returns an error wrapping eventsourcing.ErrInvalidConfig that names the first invalid field.
func (c Config[T]) validate() error {
	switch {
	case c.Repository == nil:
		return invalid("Repository is required")
	case c.AggregateFactory == nil:
		return invalid("AggregateFactory is required")
	}

	return c.validateOptions()
}

// validateOptions checks the fields that depend on each other.
func (c Config[T]) validateOptions() error {
	switch {
	case c.Outbox && c.PublisherBatchSize <= 0:
		return invalid("PublisherBatchSize must be above 0 with Outbox")
	case c.EventStreamBuffer < 0:
		return invalid("EventStreamBuffer must not be negative")
	case c.ReadModel != nil && !c.Outbox:
		return invalid("ReadModel needs Outbox")
	case c.ReadModel != nil && c.ReadModel.Created == "":
		return invalid("ReadModel.Created is required")
	}

	return nil
}

func invalid(detail string) error {
	return fmt.Errorf("%w: %s", eventsourcing.ErrInvalidConfig, detail)
}
