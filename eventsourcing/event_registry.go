package eventsourcing

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

type EventRegistry[T Aggregate] interface {
	Register(eventType EventType, factory func() Event[T])
	Hydrate(base EventBase[T], data []byte) (Event[T], error)

	// EventTypeOf returns the event type under which the Go type of the event is registered
	EventTypeOf(event Event[T]) (EventType, error)
}

type registration[T Aggregate] struct {
	factory func() Event[T]
	goType  reflect.Type
}

type eventRegistry[T Aggregate] struct {
	registry map[EventType]registration[T]
}

func NewEventRegistry[T Aggregate]() *eventRegistry[T] {
	return &eventRegistry[T]{
		registry: make(map[EventType]registration[T]),
	}
}

// Register registers the factory of an event type.
// The Go type of the events returned by the factory identifies the event type of emitted events.
func (r *eventRegistry[T]) Register(eventType EventType, factory func() Event[T]) {
	r.registry[eventType] = registration[T]{factory: factory, goType: reflect.TypeOf(factory())}
}

func (r eventRegistry[T]) EventTypeOf(event Event[T]) (EventType, error) {
	goType := reflect.TypeOf(event)

	var matches []string
	for eventType, reg := range r.registry {
		if reg.goType == goType {
			matches = append(matches, string(eventType))
		}
	}

	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: no event type registered for %T", ErrUnknownEventType, event)
	case 1:
		return EventType(matches[0]), nil
	default:
		sort.Strings(matches)

		return "", fmt.Errorf("%w: %T is registered under event types %s", ErrEventAlreadyRegistered, event, strings.Join(matches, ", "))
	}
}

func (r eventRegistry[T]) create(eventType EventType) (Event[T], error) {
	reg, ok := r.registry[eventType]
	if !ok {
		return nil, fmt.Errorf("%w: event type %s not registered", ErrUnknownEventType, eventType)
	}

	return reg.factory(), nil
}

func (r eventRegistry[T]) Hydrate(base EventBase[T], data []byte) (Event[T], error) {
	event, err := r.create(base.EventType())
	if err != nil {
		return nil, fmt.Errorf("failed to create empty event: %w", err)
	}

	err = json.Unmarshal(data, event)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal event: %w", err)
	}

	setter, ok := event.(baseSetter[T])
	if !ok || !setter.setBase(base) {
		return nil, fmt.Errorf("event type %s: %T does not embed a non-nil EventBase", base.EventType(), event)
	}

	return event, nil
}
