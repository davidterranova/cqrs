package cqrs

import (
	"fmt"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
)

// EventRegistration registers one event type with the Go type of its sample.
type EventRegistration[T eventsourcing.Aggregate] struct {
	Type eventsourcing.EventType
	// Sample is a pointer to the event, for example &EvtGroupCreated{}. Only its type is used.
	Sample eventsourcing.Event[T]
}

// ReadModelConfig asks for an in-memory read model. It is filled from the stored events by New, then kept up to
// date by a projector.
type ReadModelConfig struct {
	// Created is the event type that creates an aggregate in the read model (required)
	Created eventsourcing.EventType
	// Deleted is the event type that deletes an aggregate from the read model (optional)
	Deleted eventsourcing.EventType
	// Consumer names the projector; it defaults to "<aggregate type>-read-model". Processes sharing a name share
	// the deliveries, so each process needs its own to hold a complete read model.
	Consumer string
	// Retry says what happens to an event the read model fails to apply; the zero value retries for ever,
	// waiting from 100ms up to 1 minute
	Retry eventsourcing.RetryPolicy
	// PollEvery is the wait of the projector when nothing is due; it defaults to 100ms
	PollEvery time.Duration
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

	// Cache configures the cache of the command handler; its zero value is an unlimited cache with no TTL
	Cache eventsourcing.CacheOption

	// ReadModel asks for an in-memory read model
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

// validateOptions checks the optional parts of the configuration.
func (c Config[T]) validateOptions() error {
	switch {
	case c.ReadModel != nil && c.ReadModel.Created == "":
		return invalid("ReadModel.Created is required")
	case c.ReadModel != nil && c.ReadModel.PollEvery < 0:
		return invalid("ReadModel.PollEvery must not be negative")
	}

	return nil
}

func invalid(detail string) error {
	return fmt.Errorf("%w: %s", eventsourcing.ErrInvalidConfig, detail)
}
