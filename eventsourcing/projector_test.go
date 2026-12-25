//go:build unit

package eventsourcing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjector(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := eventrepository.NewInMemoryEventRepository()
	registry := newTestRegistry()
	handled := make(chan int, 10)
	failures := 1
	projector, err := eventsourcing.NewProjector(ctx, eventsourcing.ProjectorConfig[testAgg]{
		Queue:       repo,
		Consumer:    eventsourcing.Consumer{Name: "read-model", AggregateType: testAggType},
		Registry:    registry,
		UserFactory: newTestUser,
		Handle: func(_ context.Context, e eventsourcing.Event[testAgg]) error {
			if failures > 0 {
				failures--
				return errors.New("read database unavailable")
			}
			handled <- e.AggregateVersion()

			return nil
		},
		PollEvery: time.Millisecond,
	})
	require.NoError(t, err)
	go projector.Run(ctx)

	env := testEnv{
		store:  eventsourcing.NewEventStore[testAgg](repo, registry, newTestUser, false),
		issuer: newTestUser(),
	}
	env.handler = eventsourcing.NewCommandHandler[testAgg](env.store, registry, newTestAgg, eventsourcing.CacheOption{})
	_, err = env.handle(t, uuid.New(), testCmd{n: 3, create: true})
	require.NoError(t, err)

	for _, version := range []int{0, 1, 2} {
		select {
		case got := <-handled:
			assert.Equal(t, version, got)
		case <-time.After(5 * time.Second):
			t.Fatal("event not delivered")
		}
	}
}

func TestNewProjectorRejectsAnIncompleteConfig(t *testing.T) {
	_, err := eventsourcing.NewProjector(context.Background(), eventsourcing.ProjectorConfig[testAgg]{})

	assert.ErrorIs(t, err, eventsourcing.ErrInvalidConfig)
}

func TestRetryPolicyDelay(t *testing.T) {
	policy := eventsourcing.RetryPolicy{Backoff: time.Second, MaxBackoff: 5 * time.Second}

	for attempts, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 4: 5 * time.Second, 90: 5 * time.Second} {
		assert.Equal(t, want, policy.Delay(attempts), "after %d failures", attempts)
	}
}
