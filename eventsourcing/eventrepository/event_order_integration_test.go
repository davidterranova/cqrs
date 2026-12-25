//go:build integration

package eventrepository_test

import (
	"context"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPGEventRepositoryOrder(t *testing.T) {
	ctx := context.Background()
	repo, err := eventrepository.NewPGEventRepository(testDB(t), "")
	require.NoError(t, err)

	// a type of its own, so the events of other tests stay out
	aggregateType := eventsourcing.AggregateType("order-" + uuid.NewString())
	aggregateId := uuid.New()
	event := func(version int) eventsourcing.EventInternal {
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
	for _, version := range []int{2, 0, 1} {
		require.NoError(t, repo.Save(ctx, true, event(version)))
	}

	t.Run("an aggregate is loaded by version", func(t *testing.T) {
		events, err := repo.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateId(aggregateId)))
		require.NoError(t, err)
		assert.Equal(t, []int{0, 1, 2}, versions(events))
	})

	t.Run("unpublished events are returned by version", func(t *testing.T) {
		events, err := repo.GetUnpublished(ctx, aggregateType, 10)
		require.NoError(t, err)
		assert.Equal(t, []int{0, 1, 2}, versions(events))
	})
}

func versions(events []eventsourcing.EventInternal) []int {
	res := make([]int, 0, len(events))
	for _, e := range events {
		res = append(res, e.AggregateVersion)
	}

	return res
}

func TestPGEventRepositoryAfterVersion(t *testing.T) {
	ctx := context.Background()
	repo, err := eventrepository.NewPGEventRepository(testDB(t), "")
	require.NoError(t, err)

	aggregateId := uuid.New()
	for version := 0; version < 3; version++ {
		require.NoError(t, repo.Save(ctx, false, eventsourcing.EventInternal{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    uuid.NewString(),
			EventType:        "created",
			EventData:        []byte(`{}`),
			AggregateId:      aggregateId,
			AggregateType:    "after-version",
			AggregateVersion: version,
		}))
	}

	events, err := repo.Get(ctx, eventsourcing.NewEventQuery(
		eventsourcing.EventQueryWithAggregateId(aggregateId),
		eventsourcing.EventQueryWithAfterVersion(0),
	))

	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, versions(events))
}
