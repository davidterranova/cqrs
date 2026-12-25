//go:build unit || integration

package eventrepository_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type queueRepository interface {
	eventsourcing.EventRepository
	eventsourcing.DeliveryQueue
}

var errHandler = errors.New("handler failed")

// evtCreated is the event type of the test events.
const evtCreated eventsourcing.EventType = "created"

// deliveryCase has a consumer and an aggregate type of its own, so the cases of one database stay apart.
type deliveryCase struct {
	repo     queueRepository
	consumer eventsourcing.Consumer
}

func newDeliveryCase(t *testing.T, repo queueRepository) deliveryCase {
	t.Helper()

	name := uuid.NewString()
	c := deliveryCase{repo: repo, consumer: eventsourcing.Consumer{Name: name, AggregateType: eventsourcing.AggregateType("delivery-" + name)}}
	require.NoError(t, repo.Register(context.Background(), c.consumer))

	return c
}

func (c deliveryCase) save(t *testing.T, aggregateId uuid.UUID, versions ...int) {
	t.Helper()

	for _, version := range versions {
		require.NoError(t, c.repo.Save(context.Background(), eventsourcing.EventInternal{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    uuid.NewString(),
			EventType:        evtCreated,
			EventData:        []byte(`{}`),
			AggregateId:      aggregateId,
			AggregateType:    c.consumer.AggregateType,
			AggregateVersion: version,
		}))
	}
}

type received struct {
	aggregateId uuid.UUID
	version     int
}

// drain delivers until nothing is due and returns what handle accepted.
func (c deliveryCase) drain(t *testing.T, policy eventsourcing.RetryPolicy, fail func(received) bool) []received {
	t.Helper()

	var got []received
	for i := 0; i < 100; i++ {
		found, err := c.repo.Deliver(context.Background(), c.consumer.Name, policy, func(_ context.Context, e eventsourcing.EventInternal) error {
			r := received{aggregateId: e.AggregateId, version: e.AggregateVersion}
			if fail != nil && fail(r) {
				return errHandler
			}
			got = append(got, r)

			return nil
		})
		if err != nil {
			require.ErrorIs(t, err, errHandler)
		}
		if !found {
			return got
		}
	}
	t.Fatal("the queue never emptied")

	return nil
}

func testDelivery(t *testing.T, repo queueRepository) {
	t.Helper()

	t.Run("events of an aggregate are delivered once, by version", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		id := uuid.New()
		c.save(t, id, 2, 0, 1)

		assert.Equal(t, []received{{id, 0}, {id, 1}, {id, 2}}, c.drain(t, eventsourcing.RetryPolicy{}, nil))
		assert.Empty(t, c.drain(t, eventsourcing.RetryPolicy{}, nil))
	})

	t.Run("a handler that recovers receives everything, in order", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		id := uuid.New()
		c.save(t, id, 0, 1)
		failures := 2

		got := c.drain(t, eventsourcing.RetryPolicy{}, func(received) bool {
			failures--

			return failures >= 0
		})

		assert.Equal(t, []received{{id, 0}, {id, 1}}, got)
	})

	t.Run("an event that always fails blocks its aggregate only", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		blocked, other := uuid.New(), uuid.New()
		c.save(t, blocked, 0, 1)
		c.save(t, other, 0, 1)

		got := c.drain(t, eventsourcing.RetryPolicy{MaxAttempts: 3}, func(r received) bool { return r.aggregateId == blocked })

		assert.Equal(t, []received{{other, 0}, {other, 1}}, got)
		assert.Empty(t, c.drain(t, eventsourcing.RetryPolicy{}, nil), "the failed delivery is kept and not retried")
	})

	t.Run("a failed delivery waits for its backoff", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		c.save(t, uuid.New(), 0)
		policy := eventsourcing.RetryPolicy{Backoff: time.Hour}

		assert.Empty(t, c.drain(t, policy, func(received) bool { return true }))
		assert.Empty(t, c.drain(t, policy, nil))
	})

	testDeliveryWorkersAndConsumers(t, repo)
}

func testDeliveryWorkersAndConsumers(t *testing.T, repo queueRepository) {
	t.Helper()

	t.Run("an interrupted worker leaves the event to another", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		id := uuid.New()
		c.save(t, id, 0)
		ctx, cancel := context.WithCancel(context.Background())

		_, err := c.repo.Deliver(ctx, c.consumer.Name, eventsourcing.RetryPolicy{MaxAttempts: 1}, func(context.Context, eventsourcing.EventInternal) error {
			cancel()

			return nil
		})

		require.Error(t, err)
		assert.Equal(t, []received{{id, 0}}, c.drain(t, eventsourcing.RetryPolicy{}, nil))
	})

	t.Run("two workers never hold one aggregate", func(t *testing.T) { testExclusiveClaim(t, newDeliveryCase(t, repo)) })

	t.Run("a consumer receives the events saved since it registered", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		late := eventsourcing.Consumer{Name: uuid.NewString(), AggregateType: c.consumer.AggregateType}
		id := uuid.New()
		c.save(t, id, 0)
		require.NoError(t, repo.Register(context.Background(), late, c.consumer))
		c.save(t, id, 1)

		assert.Len(t, c.drain(t, eventsourcing.RetryPolicy{}, nil), 2)
		assert.Equal(t, []received{{id, 1}}, deliveryCase{repo: repo, consumer: late}.drain(t, eventsourcing.RetryPolicy{}, nil))
	})

	t.Run("requeue delivers again, failed events included", func(t *testing.T) {
		c := newDeliveryCase(t, repo)
		done, failed := uuid.New(), uuid.New()
		c.save(t, done, 0)
		c.save(t, failed, 0, 1)
		policy := eventsourcing.RetryPolicy{MaxAttempts: 1}
		c.drain(t, policy, func(r received) bool { return r.aggregateId == failed })

		for id, want := range map[uuid.UUID]int{done: 1, failed: 2} {
			count, err := repo.Requeue(context.Background(), c.consumer.AggregateType, id)
			require.NoError(t, err)
			assert.Equal(t, want, count)
		}

		assert.ElementsMatch(t, []received{{done, 0}, {failed, 0}, {failed, 1}}, c.drain(t, policy, nil))
	})

	testConsumerOperations(t, repo)

	t.Run("a consumer keeps its aggregate type", func(t *testing.T) {
		c := newDeliveryCase(t, repo)

		err := repo.Register(context.Background(), eventsourcing.Consumer{Name: c.consumer.Name, AggregateType: "other"})

		assert.ErrorIs(t, err, eventsourcing.ErrConsumerConflict)
	})
}

func testExclusiveClaim(t *testing.T, c deliveryCase) {
	t.Helper()

	busy, free := uuid.New(), uuid.New()
	c.save(t, busy, 0, 1)
	held, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := c.repo.Deliver(context.Background(), c.consumer.Name, eventsourcing.RetryPolicy{}, func(context.Context, eventsourcing.EventInternal) error {
			close(held)
			<-release

			return nil
		})
		assert.NoError(t, err)
	}()
	<-held
	c.save(t, free, 0)

	got := c.drain(t, eventsourcing.RetryPolicy{}, nil)
	close(release)
	wg.Wait()

	assert.Equal(t, []received{{free, 0}}, got, "the next event of the held aggregate waits")
	assert.Equal(t, []received{{busy, 1}}, c.drain(t, eventsourcing.RetryPolicy{}, nil))
}
