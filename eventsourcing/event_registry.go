package eventsourcing

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

type EventRegistry[T Aggregate] interface {
	// Register registers an event type with the Go type of the sample event.
	// The sample must be a non-nil pointer to a struct that embeds EventBase[T] by value, for example
	// &EvtGroupCreated{}. Only its type is used.
	// It returns an error wrapping ErrEventAlreadyRegistered when the event type or the Go type
	// is already registered (the first registration stays), and one wrapping ErrInvalidConfig
	// when the sample is not usable.
	Register(eventType EventType, sample Event[T]) error
	Hydrate(base EventBase[T], data []byte) (Event[T], error)

	// EventTypeOf returns the event type under which the Go type of the event is registered
	EventTypeOf(event Event[T]) (EventType, error)
}

type eventRegistry[T Aggregate] struct {
	goTypes    map[EventType]reflect.Type
	eventTypes map[reflect.Type]EventType
}

func NewEventRegistry[T Aggregate]() *eventRegistry[T] {
	return &eventRegistry[T]{
		goTypes:    make(map[EventType]reflect.Type),
		eventTypes: make(map[reflect.Type]EventType),
	}
}

func (r *eventRegistry[T]) Register(eventType EventType, sample Event[T]) error {
	goType, err := sampleType(sample)
	if err != nil {
		return fmt.Errorf("%w: event type %s: %w", ErrInvalidConfig, eventType, err)
	}

	if _, ok := r.goTypes[eventType]; ok {
		return fmt.Errorf("%w: event type %s", ErrEventAlreadyRegistered, eventType)
	}
	if other, ok := r.eventTypes[goType]; ok {
		return fmt.Errorf("%w: %s is already registered under event type %s", ErrEventAlreadyRegistered, goType, other)
	}

	r.goTypes[eventType] = goType
	r.eventTypes[goType] = eventType

	return nil
}

// sampleType returns the Go type of a sample event, after checking that the registry can build and fill events of that type.
func sampleType[T Aggregate](sample Event[T]) (reflect.Type, error) {
	if sample == nil {
		return nil, errors.New("sample event is nil")
	}

	goType := reflect.TypeOf(sample)
	if goType.Kind() != reflect.Pointer || goType.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("sample event %s must be a pointer to a struct", goType)
	}

	setter, ok := reflect.New(goType.Elem()).Interface().(baseSetter[T])
	if !ok || !setter.setBase(EventBase[T]{}) {
		return nil, fmt.Errorf("sample event %s must embed EventBase by value", goType)
	}

	return goType, nil
}

func (r eventRegistry[T]) EventTypeOf(event Event[T]) (EventType, error) {
	eventType, ok := r.eventTypes[reflect.TypeOf(event)]
	if !ok {
		return "", fmt.Errorf("%w: no event type registered for %T", ErrUnknownEventType, event)
	}

	return eventType, nil
}

func (r eventRegistry[T]) create(eventType EventType) (Event[T], error) {
	goType, ok := r.goTypes[eventType]
	if !ok {
		return nil, fmt.Errorf("%w: event type %s not registered", ErrUnknownEventType, eventType)
	}

	event, ok := reflect.New(goType.Elem()).Interface().(Event[T])
	if !ok {
		return nil, fmt.Errorf("event type %s: %s does not implement Event", eventType, goType)
	}

	return event, nil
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
