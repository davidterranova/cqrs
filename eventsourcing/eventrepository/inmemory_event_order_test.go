//go:build unit

package eventrepository

import (
	"context"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const orderAggregateType = "order"

func TestInMemoryEventRepositoryOrder(t *testing.T) {
	ctx := context.Background()
	aggregateId := uuid.New()
	issuedAt := time.Now().UTC()

	repo := NewInMemoryEventRepository()
	for _, version := range []int{2, 0, 1} {
		require.NoError(t, repo.Save(ctx, true, eventsourcing.EventInternal{
			EventId:          uuid.New(),
			EventIssuedAt:    issuedAt,
			AggregateId:      aggregateId,
			AggregateType:    orderAggregateType,
			AggregateVersion: version,
		}))
	}
	versions := func(events []eventsourcing.EventInternal) []int {
		res := make([]int, 0, len(events))
		for _, e := range events {
			res = append(res, e.AggregateVersion)
		}

		return res
	}

	tests := []struct {
		name string
		get  func() ([]eventsourcing.EventInternal, error)
		want []int
	}{
		{
			name: "an aggregate is loaded by version",
			get: func() ([]eventsourcing.EventInternal, error) {
				return repo.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateId(aggregateId)))
			},
			want: []int{0, 1, 2},
		},
		{
			name: "the limit applies after the order",
			get: func() ([]eventsourcing.EventInternal, error) {
				return repo.Get(ctx, eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateId(aggregateId), eventsourcing.EventQueryWithLimit(2)))
			},
			want: []int{0, 1},
		},
		{
			name: "unpublished events are returned by version, up to the batch size",
			get: func() ([]eventsourcing.EventInternal, error) {
				return repo.GetUnpublished(ctx, orderAggregateType, 2)
			},
			want: []int{0, 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events, err := tt.get()
			require.NoError(t, err)
			assert.Equal(t, tt.want, versions(events))
		})
	}
}
