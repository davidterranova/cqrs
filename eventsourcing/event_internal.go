package eventsourcing

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type EventInternal struct {
	EventId          uuid.UUID
	EventIssuedAt    time.Time
	EventIssuedBy    string
	EventType        EventType
	EventData        []byte
	AggregateType    AggregateType
	AggregateId      uuid.UUID
	AggregateVersion int
	// Claims and Releases are applied when the event is saved; they are empty on loaded events
	Claims   []UniqueValue
	Releases []UniqueValue
}

func toEventInternalSlice[T Aggregate](events []Event[T]) ([]EventInternal, error) {
	internalEvents := make([]EventInternal, 0, len(events))
	for _, e := range events {
		internalEvent, err := toEventInternal(e)
		if err != nil {
			return nil, err
		}
		internalEvents = append(internalEvents, internalEvent)
	}

	return internalEvents, nil
}

func toEventInternal[T Aggregate](e Event[T]) (EventInternal, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return EventInternal{}, fmt.Errorf("%w: failed to marshal event", err)
	}

	internal := EventInternal{
		EventId:          e.Id(),
		EventIssuedAt:    e.IssuedAt(),
		EventIssuedBy:    e.IssuedBy().String(),
		EventType:        e.EventType(),
		EventData:        data,
		AggregateType:    e.AggregateType(),
		AggregateId:      e.AggregateId(),
		AggregateVersion: e.AggregateVersion(),
	}
	if claimer, ok := e.(UniqueClaimer); ok {
		internal.Claims = claimer.UniqueClaims()
	}
	if releaser, ok := e.(UniqueReleaser); ok {
		internal.Releases = releaser.UniqueReleases()
	}
	for _, v := range append(append([]UniqueValue{}, internal.Claims...), internal.Releases...) {
		if v.Scope == "" || v.Value == "" {
			return EventInternal{}, fmt.Errorf("%w: event %s of type %s", ErrInvalidUniqueValue, e.Id(), e.EventType())
		}
	}

	return internal, nil
}

func FromEventInternalSlice[T Aggregate](internalEvents []EventInternal, registry EventRegistry[T], userFactory UserFactory) ([]Event[T], error) {
	events := make([]Event[T], 0, len(internalEvents))
	for _, internalEvent := range internalEvents {
		event, err := fromEventInternal(internalEvent, registry, userFactory)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}

	return events, nil
}

func fromEventInternal[T Aggregate](internalEvent EventInternal, registry EventRegistry[T], userFactory UserFactory) (Event[T], error) {
	issuedBy := userFactory()
	err := issuedBy.FromString(internalEvent.EventIssuedBy)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal user of event %s (%s): %w", internalEvent.EventId, internalEvent.EventType, err)
	}

	return registry.Hydrate(
		*NewEventBaseFromRepository[T](
			internalEvent.EventId,
			internalEvent.EventType,
			issuedBy,
			internalEvent.EventIssuedAt,
			internalEvent.AggregateType,
			internalEvent.AggregateId,
			internalEvent.AggregateVersion,
		),
		internalEvent.EventData,
	)
}
