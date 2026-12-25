//go:build unit

package admin_test

import (
	"context"
	"testing"
	"time"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/admin"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	aggType     eventsourcing.AggregateType = "counter"
	evtCreated  eventsourcing.EventType     = "counter.created"
	evtIncrBy   eventsourcing.EventType     = "counter.incremented"
	incrementBy                             = 10
)

type counter struct {
	*eventsourcing.AggregateBase[counter]
	total int
}

func newCounter() *counter {
	return &counter{AggregateBase: eventsourcing.NewAggregateBase[counter](uuid.Nil, 0)}
}

func (counter) AggregateType() eventsourcing.AggregateType { return aggType }

type user struct{ id uuid.UUID }

func newUser() eventsourcing.User { return &user{id: uuid.New()} }

func (u *user) Id() uuid.UUID  { return u.id }
func (u *user) String() string { return u.id.String() }
func (u *user) FromString(s string) (err error) {
	u.id, err = uuid.Parse(s)

	return err
}

type created struct {
	eventsourcing.EventBase[counter]
}

func (e created) Apply(c *counter) error {
	c.Init(e)

	return nil
}

type incremented struct {
	eventsourcing.EventBase[counter]
	By int
}

func (e incremented) Apply(c *counter) error {
	c.Process(e)
	c.total += e.By

	return nil
}

// createAndIncrement emits a creation event and two increments
type createAndIncrement struct {
	eventsourcing.CommandBase[counter]
}

func (c createAndIncrement) Apply(*counter) ([]eventsourcing.Event[counter], error) {
	return []eventsourcing.Event[counter]{
		&created{},
		&incremented{By: incrementBy},
		&incremented{By: incrementBy},
	}, nil
}

func TestAppLoadAggregate(t *testing.T) {
	stack, err := cqrs.New(context.Background(), cqrs.Config[counter]{
		Repository:       eventrepository.NewInMemoryEventRepository(),
		UserFactory:      newUser,
		AggregateFactory: newCounter,
		Events: []cqrs.EventRegistration[counter]{
			{Type: evtCreated, Sample: &created{}},
			{Type: evtIncrBy, Sample: &incremented{}},
		},
		Cache: eventsourcing.CacheOption{Disabled: true},
	})
	require.NoError(t, err)

	id := uuid.New()
	_, err = stack.CommandHandler.HandleCommand(context.Background(), createAndIncrement{
		CommandBase: eventsourcing.NewCommandBase[counter](id, newUser()),
	})
	require.NoError(t, err)

	app, err := admin.NewApp(stack)
	require.NoError(t, err)

	tests := []struct {
		name        string
		toVersion   int
		wantTotal   int
		wantVersion int
	}{
		{name: "all versions", toVersion: admin.AllVersions, wantTotal: 2 * incrementBy, wantVersion: 2},
		{name: "up to version 1", toVersion: 1, wantTotal: incrementBy, wantVersion: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			agg, err := app.LoadAggregate(ctx, id, tt.toVersion)
			require.NoError(t, err)

			assert.Equal(t, id, agg.AggregateId())
			assert.Equal(t, tt.wantTotal, agg.total)
			assert.Equal(t, tt.wantVersion, agg.AggregateVersion())
		})
	}
}

func TestAppRepublishAggregate(t *testing.T) {
	ctx := context.Background()
	repo := eventrepository.NewInMemoryEventRepository()
	stack, err := cqrs.New(ctx, cqrs.Config[counter]{
		Repository:       repo,
		UserFactory:      newUser,
		AggregateFactory: newCounter,
		Events: []cqrs.EventRegistration[counter]{
			{Type: evtCreated, Sample: &created{}},
			{Type: evtIncrBy, Sample: &incremented{}},
		},
	})
	require.NoError(t, err)
	consumer := eventsourcing.Consumer{Name: "projection", AggregateType: aggType}
	require.NoError(t, repo.Register(ctx, consumer))
	id := uuid.New()
	_, err = stack.CommandHandler.HandleCommand(ctx, createAndIncrement{CommandBase: eventsourcing.NewCommandBase[counter](id, newUser())})
	require.NoError(t, err)
	app, err := admin.NewApp(stack)
	require.NoError(t, err)

	// drain returns the number of events delivered
	drain := func() int {
		for count := 0; ; count++ {
			found, err := repo.Deliver(ctx, consumer.Name, eventsourcing.RetryPolicy{}, func(context.Context, eventsourcing.EventInternal) error { return nil })
			require.NoError(t, err)
			if !found {
				return count
			}
		}
	}
	require.Equal(t, 3, drain())

	count, err := app.RepublishAggregate(ctx, id)

	require.NoError(t, err)
	assert.Equal(t, 3, count)
	assert.Equal(t, 3, drain())
}

func TestNewApp(t *testing.T) {
	_, err := admin.NewApp[counter](nil)

	require.ErrorIs(t, err, eventsourcing.ErrInvalidConfig)
}
