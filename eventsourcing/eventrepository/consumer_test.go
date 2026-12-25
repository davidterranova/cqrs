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

func testConsumerOperations(t *testing.T, repo queueRepository) {
	t.Helper()

	t.Run("a paused consumer receives nothing and loses nothing", func(t *testing.T) { testPause(t, newDeliveryCase(t, repo)) })
	t.Run("pause waits for the delivery being handled", func(t *testing.T) { testPauseWaits(t, newDeliveryCase(t, repo)) })
	t.Run("backfill delivers the whole history again, in order", func(t *testing.T) { testBackfill(t, newDeliveryCase(t, repo)) })
	t.Run("failed deliveries are counted and can be retried", func(t *testing.T) { testRetryAndStats(t, newDeliveryCase(t, repo)) })
	t.Run("an unregistered consumer is gone", func(t *testing.T) { testUnregister(t, newDeliveryCase(t, repo)) })
	t.Run("a consumer registered during writes misses no event", func(t *testing.T) { testRegisterDuringWrites(t, newDeliveryCase(t, repo)) })
}

func testPause(t *testing.T, c deliveryCase) {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	require.NoError(t, c.repo.Pause(ctx, c.consumer.Name))
	c.save(t, id, 0)

	assert.Empty(t, c.drain(t, eventsourcing.RetryPolicy{}, nil))
	require.NoError(t, c.repo.Resume(ctx, c.consumer.Name))
	assert.Equal(t, []received{{id, 0}}, c.drain(t, eventsourcing.RetryPolicy{}, nil))
}

func testPauseWaits(t *testing.T, c deliveryCase) {
	t.Helper()
	c.save(t, uuid.New(), 0)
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
	paused := make(chan error, 1)
	go func() { paused <- c.repo.Pause(context.Background(), c.consumer.Name) }()

	select {
	case err := <-paused:
		require.NoError(t, err)
		t.Error("paused while a delivery was being handled")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	select {
	case err := <-paused:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("never paused")
	}
}

func testBackfill(t *testing.T, c deliveryCase) {
	t.Helper()
	ctx := context.Background()
	first, second := uuid.New(), uuid.New()
	c.save(t, first, 0, 1, 2)
	c.save(t, second, 0, 1)
	require.NoError(t, c.repo.Unregister(ctx, c.consumer.Name))
	require.NoError(t, c.repo.Register(ctx, c.consumer))
	c.save(t, first, 3) // queued before the backfill, which must not deliver it first

	count, err := c.repo.Backfill(ctx, c.consumer.Name, 2)

	require.NoError(t, err)
	assert.Equal(t, 6, count)
	got := map[uuid.UUID][]int{}
	for _, r := range c.drain(t, eventsourcing.RetryPolicy{}, nil) {
		got[r.aggregateId] = append(got[r.aggregateId], r.version)
	}
	assert.Equal(t, map[uuid.UUID][]int{first: {0, 1, 2, 3}, second: {0, 1}}, got)
	stats, err := c.repo.Stats(ctx, c.consumer.Name)
	require.NoError(t, err)
	assert.Equal(t, eventsourcing.ConsumerStats{}, stats, "resumed, with nothing left")
}

func testRetryAndStats(t *testing.T, c deliveryCase) {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	c.save(t, id, 0, 1)
	policy := eventsourcing.RetryPolicy{MaxAttempts: 1}
	c.drain(t, policy, func(received) bool { return true })
	time.Sleep(10 * time.Millisecond)

	stats, err := c.repo.Stats(ctx, c.consumer.Name)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Failed)
	assert.Equal(t, 1, stats.Pending)
	assert.Positive(t, stats.OldestPending)

	count, err := c.repo.RetryFailed(ctx, c.consumer.Name)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, []received{{id, 0}, {id, 1}}, c.drain(t, policy, nil))
}

func testUnregister(t *testing.T, c deliveryCase) {
	t.Helper()
	ctx := context.Background()
	c.save(t, uuid.New(), 0)
	require.NoError(t, c.repo.Unregister(ctx, c.consumer.Name))
	require.NoError(t, c.repo.Unregister(ctx, c.consumer.Name))

	assert.Empty(t, c.drain(t, eventsourcing.RetryPolicy{}, nil))
	for _, err := range []error{
		c.repo.Pause(ctx, c.consumer.Name),
		c.repo.Resume(ctx, c.consumer.Name),
		second(c.repo.Backfill(ctx, c.consumer.Name, 1)),
		second(c.repo.RetryFailed(ctx, c.consumer.Name)),
		second(c.repo.Stats(ctx, c.consumer.Name)),
	} {
		assert.ErrorIs(t, err, eventsourcing.ErrUnknownConsumer)
	}
}

func second[T any](_ T, err error) error { return err }

func testRegisterDuringWrites(t *testing.T, c deliveryCase) {
	t.Helper()
	late := eventsourcing.Consumer{Name: uuid.NewString(), AggregateType: c.consumer.AggregateType}
	started, registered := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	var after []uuid.UUID
	wg.Add(1)
	// writes before, during and after the registration
	go func() {
		defer wg.Done()
		for i := 0; len(after) < 10; i++ {
			id := uuid.New()
			var done bool
			select {
			case <-registered:
				done = true
			default:
			}
			c.save(t, id, 0)
			if done {
				after = append(after, id)
			}
			if i == 5 {
				close(started)
			}
		}
	}()
	<-started
	require.NoError(t, c.repo.Register(context.Background(), late))
	close(registered)
	wg.Wait()

	// every write started after the registration returned is delivered to the late consumer
	got := map[uuid.UUID]bool{}
	for _, r := range (deliveryCase{repo: c.repo, consumer: late}).drain(t, eventsourcing.RetryPolicy{}, nil) {
		got[r.aggregateId] = true
	}
	require.Len(t, after, 10)
	for _, id := range after {
		assert.True(t, got[id], "event of %s", id)
	}
}
