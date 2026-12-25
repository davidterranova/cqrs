//go:build unit || integration

package eventrepository_test

import (
	"context"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/readmodel"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tallyType eventsourcing.AggregateType = "tally"
	evtOpened eventsourcing.EventType     = "tally.opened"
	evtAdded  eventsourcing.EventType     = "tally.added"
)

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

// tallies is a read model fed by a consumer of its own.
type tallies struct {
	c  deliveryCase
	rm *readmodel.InMemoryReadModel[tally]
}

func newTallyModel() *readmodel.InMemoryReadModel[tally] {
	return readmodel.NewInMemoryReadModel[tally](newTally, evtOpened, eventsourcing.EvtTypeNil)
}

func (m *tallies) handle(ctx context.Context, e eventsourcing.EventInternal) error {
	eventType := evtAdded
	if e.AggregateVersion == 0 {
		eventType = evtOpened
	}

	return m.rm.HandleEvent(ctx, &added{EventBase: *eventsourcing.NewEventBaseFromRepository[tally](
		e.EventId, eventType, nil, e.EventIssuedAt, e.AggregateType, e.AggregateId, e.AggregateVersion)})
}

func (m *tallies) drain(t *testing.T) {
	t.Helper()

	for {
		found, err := m.c.repo.Deliver(context.Background(), m.c.consumer.Name, eventsourcing.RetryPolicy{}, m.handle)
		require.NoError(t, err)
		if !found {
			return
		}
	}
}

func (m *tallies) totals(t *testing.T) map[uuid.UUID]int {
	t.Helper()

	all, err := m.rm.Find(context.Background(), nil)
	require.NoError(t, err)
	res := make(map[uuid.UUID]int, len(all))
	for _, a := range all {
		res[a.AggregateId()] = a.total
	}

	return res
}

func testReadModel(t *testing.T, repo queueRepository) {
	t.Helper()

	t.Run("a rebuilt read model equals the live one", func(t *testing.T) {
		ctx := context.Background()
		live := &tallies{c: newDeliveryCase(t, repo), rm: newTallyModel()}
		first, second := uuid.New(), uuid.New()
		live.c.save(t, first, 0, 1, 2)
		live.drain(t)
		live.c.save(t, second, 0)
		live.c.save(t, first, 3)
		live.drain(t)
		want := map[uuid.UUID]int{first: 4, second: 1}
		require.Equal(t, want, live.totals(t))

		require.NoError(t, repo.Pause(ctx, live.c.consumer.Name))
		live.rm = newTallyModel()
		_, err := repo.Backfill(ctx, live.c.consumer.Name, 2)
		require.NoError(t, err)
		live.drain(t)

		assert.Equal(t, want, live.totals(t))
	})

	// The worker is stopped after the read model update and before the acknowledgement, then another takes over.
	t.Run("an event delivered twice has one effect", func(t *testing.T) {
		m := &tallies{c: newDeliveryCase(t, repo), rm: newTallyModel()}
		id := uuid.New()
		m.c.save(t, id, 0)

		interrupted, stop := context.WithTimeout(context.Background(), time.Minute)
		_, err := repo.Deliver(interrupted, m.c.consumer.Name, eventsourcing.RetryPolicy{}, func(ctx context.Context, e eventsourcing.EventInternal) error {
			err := m.handle(ctx, e)
			stop()

			return err
		})
		require.Error(t, err)
		found, err := repo.Deliver(context.Background(), m.c.consumer.Name, eventsourcing.RetryPolicy{}, m.handle)

		require.NoError(t, err)
		assert.True(t, found, "delivered again")
		assert.Equal(t, map[uuid.UUID]int{id: 1}, m.totals(t))
	})
}
