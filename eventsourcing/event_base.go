package eventsourcing

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

type EventBase[T Aggregate] struct {
	eventId          uuid.UUID
	eventIssuesAt    time.Time
	eventIssuedBy    User
	eventType        EventType
	aggregateType    AggregateType
	aggregateId      uuid.UUID
	aggregateVersion int
}

// baseSetter is implemented by every event that embeds an EventBase[T]:
// the command handler and the registry use it to fill in the base of an event.
type baseSetter[T Aggregate] interface {
	setBase(EventBase[T]) bool
}

// newEventBase creates the base of an event emitted by a command:
// a new event id and the current time (UTC).
func newEventBase[T Aggregate](eventType EventType, aggregateType AggregateType, aggregateId uuid.UUID, version int, issuedBy User) EventBase[T] {
	return EventBase[T]{
		eventId:          uuid.New(),
		eventIssuedBy:    issuedBy,
		eventIssuesAt:    time.Now().UTC(),
		eventType:        eventType,
		aggregateType:    aggregateType,
		aggregateId:      aggregateId,
		aggregateVersion: version,
	}
}

func NewEventBaseFromRepository[T Aggregate](eventId uuid.UUID, eventType EventType, issuedBy User, issuedAt time.Time, aggregateType AggregateType, aggregateId uuid.UUID, aggregateVersion int) *EventBase[T] {
	return &EventBase[T]{
		eventId:          eventId,
		eventIssuedBy:    issuedBy,
		eventIssuesAt:    issuedAt,
		eventType:        eventType,
		aggregateType:    aggregateType,
		aggregateId:      aggregateId,
		aggregateVersion: aggregateVersion,
	}
}

func (e EventBase[T]) Id() uuid.UUID {
	return e.eventId
}

func (e EventBase[T]) AggregateId() uuid.UUID {
	return e.aggregateId
}

func (e EventBase[T]) IssuedAt() time.Time {
	return e.eventIssuesAt
}

func (e EventBase[T]) AggregateType() AggregateType {
	return e.aggregateType
}

func (e EventBase[T]) IssuedBy() User {
	return e.eventIssuedBy
}

func (e EventBase[T]) EventType() EventType {
	return e.eventType
}

func (e EventBase[T]) AggregateVersion() int {
	return e.aggregateVersion
}

// setBase overwrites the base of the event. It returns false when the receiver is nil,
// which is the case of an event that embeds a nil *EventBase[T].
func (e *EventBase[T]) setBase(base EventBase[T]) bool {
	if e == nil {
		return false
	}
	e.eventId = base.eventId
	e.eventIssuesAt = base.eventIssuesAt
	e.eventIssuedBy = base.eventIssuedBy
	e.eventType = base.eventType
	e.aggregateType = base.aggregateType
	e.aggregateId = base.aggregateId
	e.aggregateVersion = base.aggregateVersion

	return true
}

func (e EventBase[T]) String() string {
	return fmt.Sprintf("#%s by:%s at:%s %s.%s on:%s", e.eventId, e.eventIssuedBy, e.eventIssuesAt, e.aggregateType, e.eventType, e.aggregateId)
}
