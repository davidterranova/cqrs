package main

import (
	"context"
	"fmt"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/davidterranova/cqrs/eventsourcing/eventstream"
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

	// write model: events are stored in memory, with an outbox to publish them
	repository := eventrepository.NewInMemoryEventRepository()
	registry := eventsourcing.NewEventRegistry[Group]()
	if err := RegisterEvents(registry); err != nil {
		return nil, fmt.Errorf("failed to register events: %w", err)
	}
	store := eventsourcing.NewEventStore[Group](repository, registry, newUser, true)
	commandHandler := eventsourcing.NewCommandHandler[Group](store, registry, NewGroup, eventsourcing.CacheOption{})

	// read model: it is fed from the event stream
	stream := eventstream.NewInMemoryPubSub[Group](ctx, 10)
	publisher := eventsourcing.NewEventStreamPublisher[Group](repository, registry, GroupAggregateType, newUser, stream, 10, true)
	groups := NewInMemoryReadModel(stream)

	issuer := newUser()
	group, err := NewCreateHandler(commandHandler).Create(ctx, issuer, name)
	if err != nil {
		return nil, fmt.Errorf("failed to create group: %w", err)
	}

	// the publisher moves the stored events from the outbox to the stream
	go publisher.Run(ctx)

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
