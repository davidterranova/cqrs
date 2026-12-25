//go:build unit

package eventsourcing_test

import (
	"context"
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadAggregate(t *testing.T) {
	ctx := context.Background()
	repo := eventrepository.NewInMemoryEventRepository()
	registry := newTestRegistry()
	env := testEnv{
		store:  eventsourcing.NewEventStore[testAgg](repo, registry, newTestUser),
		issuer: newTestUser(),
	}
	env.handler = eventsourcing.NewCommandHandler[testAgg](env.store, registry, newTestAgg, eventsourcing.CacheOption{})
	id := uuid.New()

	_, err := env.handler.ReadAggregate(ctx, id)
	require.ErrorIs(t, err, eventsourcing.ErrAggregateNotFound)

	_, err = env.handle(t, id, testCmd{n: 1, create: true})
	require.NoError(t, err)
	agg, err := env.handler.ReadAggregate(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, id, agg.AggregateId())
	assert.Equal(t, 0, agg.AggregateVersion())

	// an event saved by another process is seen at once
	other := eventsourcing.NewCommandHandler[testAgg](env.store, registry, newTestAgg, eventsourcing.CacheOption{})
	_, err = testEnv{store: env.store, handler: other, issuer: env.issuer}.handle(t, id, testCmd{n: 1})
	require.NoError(t, err)
	agg, err = env.handler.ReadAggregate(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 1, agg.AggregateVersion())
}
