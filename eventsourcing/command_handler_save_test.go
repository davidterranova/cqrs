//go:build unit

package eventsourcing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errSaveFailed = errors.New("save failed")

// failingRepository refuses to save while fail is set.
type failingRepository struct {
	eventsourcing.EventRepository
	fail bool
}

func (r *failingRepository) Save(ctx context.Context, publishOutbox bool, events ...eventsourcing.EventInternal) error {
	if r.fail {
		return errSaveFailed
	}

	return r.EventRepository.Save(ctx, publishOutbox, events...)
}

func TestCommandHandlerKeepsNothingItDidNotSave(t *testing.T) {
	ctx := context.Background()
	repo := &failingRepository{EventRepository: eventrepository.NewInMemoryEventRepository()}
	registry := newTestRegistry()
	store := eventsourcing.NewEventStore[testAgg](repo, registry, newTestUser, false)
	handler := eventsourcing.NewCommandHandler[testAgg](store, registry, newTestAgg)
	env := testEnv{store: store, handler: handler, issuer: newTestUser()}
	id := uuid.New()
	_, err := env.handle(t, id, testCmd{n: 1, create: true})
	require.NoError(t, err)

	repo.fail = true
	_, err = env.handle(t, id, testCmd{n: 2})
	require.ErrorIs(t, err, errSaveFailed)

	agg, err := handler.HydrateAggregate(ctx, testAggType, id)
	require.NoError(t, err)
	assert.Equal(t, 0, agg.AggregateVersion(), "the version of the only stored event")
}
