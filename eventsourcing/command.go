package eventsourcing

import (
	"time"

	"github.com/google/uuid"
)

type Command[T Aggregate] interface {
	// AggregateId returns the id of the aggregate on which the command should be applied
	AggregateId() uuid.UUID
	// CreatedAt returns the time at which the command was created
	CreatedAt() time.Time
	// IssuedBy returns the user who issued the command
	IssuedBy() User

	// Check for validity of command on aggregate, mutate the aggregate and return newly emitted events
	Apply(*T) ([]Event[T], error)
}

type CommandBase[T Aggregate] struct {
	BCAggregateId uuid.UUID `validate:"required"`
	BCCreatedAt   time.Time `validate:"required"`
	BCIssuedBy    User      `validate:"required"`
}

// NewCommandBase builds the base of a command on an aggregate.
// The aggregate type is the one of T: the command handler takes it from its aggregate factory.
func NewCommandBase[T Aggregate](aggregateId uuid.UUID, issuedBy User) CommandBase[T] {
	return CommandBase[T]{
		BCAggregateId: aggregateId,
		BCIssuedBy:    issuedBy,
		BCCreatedAt:   time.Now().UTC(),
	}
}

func (c CommandBase[T]) AggregateId() uuid.UUID {
	return c.BCAggregateId
}

func (c CommandBase[T]) CreatedAt() time.Time {
	return c.BCCreatedAt
}

func (c CommandBase[T]) IssuedBy() User {
	return c.BCIssuedBy
}
