//go:build unit

package admin_test

import (
	"context"
	"testing"
	"time"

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
	*eventsourcing.EventBase[counter]
}

func (e created) Apply(c *counter) error {
	c.Init(e)

	return nil
}

type incremented struct {
	*eventsourcing.EventBase[counter]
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
	newBase := func(t eventsourcing.EventType) *eventsourcing.EventBase[counter] {
		return eventsourcing.NewEventBase[counter](aggType, t, c.AggregateId(), c.IssuedBy())
	}

	return []eventsourcing.Event[counter]{
		&created{EventBase: newBase(evtCreated)},
		&incremented{EventBase: newBase(evtIncrBy), By: incrementBy},
		&incremented{EventBase: newBase(evtIncrBy), By: incrementBy},
	}, nil
}

func TestAppLoadAggregate(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	registry := eventsourcing.NewEventRegistry[counter]()
	registry.Register(evtCreated, func() eventsourcing.Event[counter] {
		return &created{EventBase: &eventsourcing.EventBase[counter]{}}
	})
	registry.Register(evtIncrBy, func() eventsourcing.Event[counter] {
		return &incremented{EventBase: &eventsourcing.EventBase[counter]{}}
	})
	store := eventsourcing.NewEventStore[counter](repo, registry, newUser, true)
	handler := eventsourcing.NewCommandHandler[counter](store, newCounter, eventsourcing.CacheOption{Disabled: true})

	id := uuid.New()
	_, err := handler.HandleCommand(context.Background(), createAndIncrement{
		CommandBase: eventsourcing.NewCommandBase[counter](id, aggType, newUser()),
	})
	require.NoError(t, err)

	app, err := admin.NewApp[counter](repo, registry, newUser, aggType, newCounter)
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
