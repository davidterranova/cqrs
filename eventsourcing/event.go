package eventsourcing

import (
	"time"

	"github.com/google/uuid"
)

const EvtTypeNil EventType = "-"

type Event[T Aggregate] interface {
	Id() uuid.UUID
	AggregateId() uuid.UUID
	AggregateType() AggregateType
	EventType() EventType
	IssuedAt() time.Time
	IssuedBy() User
	Apply(*T) error
	AggregateVersion() int
}

type EventType string

func (et EventType) String() string {
	return string(et)
}
