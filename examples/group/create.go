package main

import (
	"context"
	"errors"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// cmdCreate is the command to create a new group
type cmdCreate struct {
	// to make cmdCreate a command
	eventsourcing.CommandBase[Group]
	// Name the property of the command
	Name string
}

// CreateHandler is the usecase handler
type CreateHandler struct {
	commandHandler eventsourcing.CommandHandler[Group]
}

func NewCreateHandler(commandHandler eventsourcing.CommandHandler[Group]) CreateHandler {
	return CreateHandler{
		commandHandler: commandHandler,
	}
}

func (h CreateHandler) Create(ctx context.Context, issuer eventsourcing.User, name string) (*Group, error) {
	// let's validate the command
	if name == "" {
		log.Error().Msg("create: invalid command")
		return nil, errors.New("create: name is required")
	}

	// aggregate is not loaded from the eventstore at this stage
	// it is cheap to perform any business logic check at this stage
	// like checking if it is possible to create a group for this issuer

	// we should return an error if the command should not be accepted

	return h.commandHandler.HandleCommand(
		ctx,
		cmdCreate{
			CommandBase: eventsourcing.NewCommandBase[Group](
				uuid.New(),         // new aggregate id
				GroupAggregateType, // aggregate type
				issuer,             // tracking who did create that group
			),
			Name: name,
		},
	)
}

// Apply returns a list of events that should be emitted when the command is applied
func (c cmdCreate) Apply(aggregate *Group) ([]eventsourcing.Event[Group], error) {
	// aggregate is at this stage loaded from write model (eventstore)
	// more advanced business logic involving the aggregate itself
	// should be done here

	return []eventsourcing.Event[Group]{
		// the new group is created
		NewEvtGroupCreated(c.AggregateId(), c.IssuedBy()),
		// the name is set
		NewEvtGroupNameSet(c.AggregateId(), c.IssuedBy(), c.Name),
	}, nil
}
