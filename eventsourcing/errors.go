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
	// ErrVersionConflict is returned when another event already holds the version of an aggregate:
	// the aggregate changed since it was loaded, so nothing is stored and the command can be retried.
	ErrVersionConflict = errors.New("aggregate version conflict")
	// ErrConsumerConflict is returned when a consumer is registered again for another aggregate type.
	ErrConsumerConflict = errors.New("consumer already registered for another aggregate type")
	// ErrUnknownConsumer is returned by an operation on a consumer that is not registered.
	ErrUnknownConsumer = errors.New("unknown consumer")
	// ErrUniqueValueTaken is returned when an event claims a value another aggregate holds.
	ErrUniqueValueTaken = errors.New("unique value already taken")
	// ErrInvalidUniqueValue is returned for a claim or a release with an empty scope or value.
	ErrInvalidUniqueValue = errors.New("invalid unique value")
)
