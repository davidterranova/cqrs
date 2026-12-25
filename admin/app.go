package admin

import (
	"context"
	"fmt"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/admin/usecase"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

const AllVersions = usecase.AllVersions

type App[T eventsourcing.Aggregate] struct {
	listEvent          *usecase.ListEventHandler
	loadAggregate      *usecase.LoadAggregateHandler[T]
	republishAggregate *usecase.RepublishAggregateHandler[T]
}

// NewApp builds the admin app from the stack of an aggregate type (see cqrs.New).
// It returns an error wrapping eventsourcing.ErrInvalidConfig when the stack is nil.
func NewApp[T eventsourcing.Aggregate](stack *cqrs.Stack[T]) (*App[T], error) {
	if stack == nil {
		return nil, fmt.Errorf("%w: stack is required", eventsourcing.ErrInvalidConfig)
	}

	// the admin app has its own command handler, with the cache disabled:
	// it never shares cached aggregates with the application
	commandHandler := eventsourcing.NewCommandHandler[T](
		stack.Store,
		stack.Registry,
		stack.Factory,
		eventsourcing.CacheOption{Disabled: true},
	)

	return &App[T]{
		listEvent: usecase.NewListEventHandler(stack.Repository),
		loadAggregate: usecase.NewLoadAggregateHandler[T](
			commandHandler,
			stack.Repository,
			stack.Registry,
			stack.UserFactory,
			stack.AggregateType,
		),
		republishAggregate: usecase.NewRepublishAggregateHandler[T](stack.Repository, stack.AggregateType),
	}, nil
}

func (a *App[T]) ListEvent(ctx context.Context, filter eventsourcing.EventQuery) ([]eventsourcing.EventInternal, error) {
	return a.listEvent.Handle(ctx, filter)
}

func (a *App[T]) LoadAggregate(ctx context.Context, aggregateId uuid.UUID, toVersion int) (*T, error) {
	return a.loadAggregate.Handle(ctx, aggregateId, toVersion)
}

func (a *App[T]) RepublishAggregate(ctx context.Context, aggregateId uuid.UUID) (int, error) {
	if a.republishAggregate == nil {
		log.Ctx(ctx).Warn().Msg("republishAggregate is nil, CQRS is disabled")
		return 0, nil
	}

	return a.republishAggregate.Handle(ctx, aggregateId)
}
