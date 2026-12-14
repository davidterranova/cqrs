package main

import (
	"context"
	"fmt"
	"time"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	group, err := run(ctx, "my group")
	cancel()
	if err != nil {
		log.Fatal().Err(err).Msg("run failed")
	}

	fmt.Printf("group %s is named %q\n", group.AggregateId(), group.Name())
}

// run wires the write model and the read model, creates a group
// and reads it back from the read model
func run(ctx context.Context, name string) (*Group, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// one call wires the write model (events stored in memory, with an outbox to publish them)
	// and the read model (fed from an in-memory event stream); with the outbox, New also starts the publisher,
	// which moves the stored events from the outbox to the stream until ctx is done
	stack, err := cqrs.New(ctx, cqrs.Config[Group]{
		Repository:         eventrepository.NewInMemoryEventRepository(),
		UserFactory:        newUser,
		AggregateFactory:   NewGroup,
		Events:             registrations(),
		Outbox:             true,
		PublisherBatchSize: 10,
		PublisherBackoff:   true,
		EventStreamBuffer:  10,
		ReadModel:          &cqrs.ReadModelConfig{Created: EvtTypeGroupCreated},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the group stack: %w", err)
	}

	issuer := newUser()
	group, err := NewCreateHandler(stack.CommandHandler).Create(ctx, issuer, name)
	if err != nil {
		return nil, fmt.Errorf("failed to create group: %w", err)
	}

	groups := NewInMemoryReadModel(stack.ReadModel)

	return waitForGroup(ctx, NewListHandler(groups), issuer, group.AggregateId(), name)
}

// waitForGroup polls the read model until it holds the group with that name:
// the read model is eventually consistent
func waitForGroup(ctx context.Context, list ListHandler, issuer eventsourcing.User, id uuid.UUID, name string) (*Group, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		groups, err := list.List(ctx, issuer, NewGroupQuery(&id))
		if err != nil {
			return nil, fmt.Errorf("failed to list groups: %w", err)
		}
		if len(groups) == 1 && groups[0].Name() == name {
			return groups[0], nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("group %s not in the read model: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}
