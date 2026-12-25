//go:build unit

package readmodel_test

import (
	"context"
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/davidterranova/cqrs/readmodel"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tallyType eventsourcing.AggregateType = "tally"

type tally struct {
	*eventsourcing.AggregateBase[tally]
	total int
}

func (tally) AggregateType() eventsourcing.AggregateType { return tallyType }

func newTally() *tally {
	return &tally{AggregateBase: eventsourcing.NewAggregateBase[tally](uuid.Nil, 0)}
}

type added struct{ eventsourcing.EventBase[tally] }

func (e added) Apply(t *tally) error {
	if e.AggregateVersion() == 0 {
		t.Init(e)
	} else {
		t.Process(e)
	}
	t.total++

	return nil
}

// The worker is stopped after the read model update and before the acknowledgement, then another takes over.
func TestAnEventDeliveredTwiceHasOneEffect(t *testing.T) {
	ctx := context.Background()
	repo := eventrepository.NewInMemoryEventRepository()
	require.NoError(t, repo.Register(ctx, eventsourcing.Consumer{Name: "tallies", AggregateType: tallyType}))
	id := uuid.New()
	require.NoError(t, repo.Save(ctx, eventsourcing.EventInternal{EventId: uuid.New(), AggregateId: id, AggregateType: tallyType}))
	rm := readmodel.NewInMemoryReadModel[tally](newTally, "added", eventsourcing.EvtTypeNil)
	handle := func(ctx context.Context, e eventsourcing.EventInternal) error {
		return rm.HandleEvent(ctx, &added{EventBase: *eventsourcing.NewEventBaseFromRepository[tally](
			e.EventId, "added", nil, e.EventIssuedAt, e.AggregateType, e.AggregateId, e.AggregateVersion)})
	}

	interrupted, stop := context.WithCancel(ctx)
	_, err := repo.Deliver(interrupted, "tallies", eventsourcing.RetryPolicy{}, func(ctx context.Context, e eventsourcing.EventInternal) error {
		err := handle(ctx, e)
		stop()

		return err
	})
	require.Error(t, err)
	found, err := repo.Deliver(ctx, "tallies", eventsourcing.RetryPolicy{}, handle)

	require.NoError(t, err)
	assert.True(t, found, "delivered again")
	got, err := rm.Get(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, got.total)
}
