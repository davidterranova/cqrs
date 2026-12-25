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

// uniqueEvent has a scope of its own per test, so the cases of one database stay apart.
func uniqueEvent(aggregateId uuid.UUID, version int, claims, releases []eventsourcing.UniqueValue) eventsourcing.EventInternal {
	return eventsourcing.EventInternal{
		EventId:          uuid.New(),
		EventIssuedAt:    time.Now().UTC(),
		EventIssuedBy:    uuid.NewString(),
		EventType:        evtCreated,
		EventData:        []byte(`{}`),
		AggregateId:      aggregateId,
		AggregateType:    "unique",
		AggregateVersion: version,
		Claims:           claims,
		Releases:         releases,
	}
}

func testUniqueValues(t *testing.T, repo eventsourcing.EventRepository) {
	t.Helper()

	ctx := context.Background()
	values := func(v ...string) []eventsourcing.UniqueValue {
		scope := t.Name()
		res := make([]eventsourcing.UniqueValue, 0, len(v))
		for _, value := range v {
			res = append(res, eventsourcing.UniqueValue{Scope: scope, Value: value})
		}

		return res
	}
	prefix := uuid.NewString()
	alice, bob := prefix+"alice", prefix+"bob"
	first, second := uuid.New(), uuid.New()
	require.NoError(t, repo.Save(ctx, uniqueEvent(first, 0, values(alice), nil)))

	t.Run("a taken value stores nothing", func(t *testing.T) {
		err := repo.Save(ctx, uniqueEvent(second, 0, values(bob, alice), nil))

		require.ErrorIs(t, err, eventsourcing.ErrUniqueValueTaken)
		events, err := repo.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateId(second)))
		require.NoError(t, err)
		assert.Empty(t, events)
		assert.NoError(t, repo.Save(ctx, uniqueEvent(uuid.New(), 0, values(bob), nil)), "the other value stayed free")
	})

	t.Run("the holder can claim it again", func(t *testing.T) {
		assert.NoError(t, repo.Save(ctx, uniqueEvent(first, 1, values(alice), nil)))
	})

	t.Run("only the holder releases it", func(t *testing.T) {
		require.NoError(t, repo.Save(ctx, uniqueEvent(second, 0, nil, values(alice))))
		require.ErrorIs(t, repo.Save(ctx, uniqueEvent(second, 1, values(alice), nil)), eventsourcing.ErrUniqueValueTaken)

		require.NoError(t, repo.Save(ctx, uniqueEvent(first, 2, values(prefix+"new"), values(alice))))
		assert.NoError(t, repo.Save(ctx, uniqueEvent(second, 1, values(alice), nil)))
	})

	t.Run("of concurrent claims one succeeds", func(t *testing.T) { testConcurrentClaims(t, repo, values(prefix+"carol")) })
}

func testConcurrentClaims(t *testing.T, repo eventsourcing.EventRepository, claim []eventsourcing.UniqueValue) {
	t.Helper()

	const claimers = 8
	errs := make([]error, claimers)
	var wg sync.WaitGroup
	for i := 0; i < claimers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = repo.Save(context.Background(), uniqueEvent(uuid.New(), 0, claim, nil))
		}(i)
	}
	wg.Wait()

	var succeeded int
	for _, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		assert.ErrorIs(t, err, eventsourcing.ErrUniqueValueTaken)
	}
	assert.Equal(t, 1, succeeded)
}
