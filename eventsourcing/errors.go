package eventsourcing

import "errors"

var (
	ErrAggregateAlreadyExists = errors.New("aggregate already exists")
	ErrAggregateNotFound      = errors.New("aggregate not found")
	ErrInvalidAggregateType   = errors.New("invalid aggregate type")
	ErrUnknownEventType       = errors.New("unknown event type")
	ErrEventAlreadyRegistered = errors.New("event already registered")
	ErrInvalidConfig          = errors.New("invalid config")
	ErrNilAggregate           = errors.New("aggregate factory returned nil")
)
