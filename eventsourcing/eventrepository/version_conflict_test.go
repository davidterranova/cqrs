//go:build unit || integration

package eventrepository_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testVersionConflict is the behaviour every event repository must have.
func testVersionConflict(t *testing.T, repo eventsourcing.EventRepository) {
	t.Helper()

	ctx := context.Background()
	aggregateType := eventsourcing.AggregateType("conflict-" + uuid.NewString())
	event := func(aggregateId uuid.UUID, version int) eventsourcing.EventInternal {
		return eventsourcing.EventInternal{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    uuid.NewString(),
			EventType:        "created",
			EventData:        []byte(`{}`),
			AggregateId:      aggregateId,
			AggregateType:    aggregateType,
			AggregateVersion: version,
		}
	}
	stored := func(t *testing.T, aggregateId uuid.UUID) int {
		t.Helper()

		events, err := repo.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateId(aggregateId)))
		require.NoError(t, err)

		return len(events)
	}

	t.Run("a version already stored is refused, and nothing of the batch is stored", func(t *testing.T) {
		id := uuid.New()
		require.NoError(t, repo.Save(ctx, true, event(id, 0)))

		err := repo.Save(ctx, true, event(id, 1), event(id, 0))

		assert.ErrorIs(t, err, eventsourcing.ErrVersionConflict)
		assert.Equal(t, 1, stored(t, id))
	})

	t.Run("a batch cannot hold a version twice", func(t *testing.T) {
		id := uuid.New()

		err := repo.Save(ctx, true, event(id, 0), event(id, 0))

		assert.ErrorIs(t, err, eventsourcing.ErrVersionConflict)
		assert.Equal(t, 0, stored(t, id))
	})

	t.Run("of concurrent writers of one version, one wins", func(t *testing.T) {
		id := uuid.New()

		won := saveConcurrently(t, repo, event(id, 0), event(id, 0), event(id, 0), event(id, 0), event(id, 0))

		assert.Equal(t, 1, won)
		assert.Equal(t, 1, stored(t, id))
	})
}

// saveConcurrently saves each event from its own goroutine and returns how many were stored;
// the others must be refused as version conflicts.
func saveConcurrently(t *testing.T, repo eventsourcing.EventRepository, events ...eventsourcing.EventInternal) int {
	t.Helper()

	errs := make([]error, len(events))
	var wg sync.WaitGroup
	for i := range events {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// an event id of its own: only the version collides
			events[i].EventId = uuid.New()
			errs[i] = repo.Save(context.Background(), true, events[i])
		}(i)
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		assert.ErrorIs(t, err, eventsourcing.ErrVersionConflict)
	}

	return won
}
