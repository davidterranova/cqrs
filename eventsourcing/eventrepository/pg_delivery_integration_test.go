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

func TestPGEventRepositoryDelivery(t *testing.T) {
	repo, err := eventrepository.NewPGEventRepository(testDB(t), "")
	require.NoError(t, err)

	testDelivery(t, repo)
}

func TestPGEventRepositoryReadModel(t *testing.T) {
	repo, err := eventrepository.NewPGEventRepository(testDB(t), "")
	require.NoError(t, err)

	testReadModel(t, repo)
}

// A write holds the consumers until it commits: a registration cannot slip between its events and their deliveries.
func TestPGEventRepositoryRegisterWaitsForWriters(t *testing.T) {
	db := testDB(t)
	repo, err := eventrepository.NewPGEventRepository(db, "")
	require.NoError(t, err)

	writer := db.Begin()
	require.NoError(t, writer.Error)
	require.NoError(t, writer.Exec("LOCK TABLE eventstore.events_consumers IN SHARE MODE").Error)
	defer writer.Rollback()

	registered := make(chan error, 1)
	go func() {
		registered <- repo.Register(context.Background(), eventsourcing.Consumer{Name: uuid.NewString(), AggregateType: "waiting"})
	}()

	select {
	case <-registered:
		t.Fatal("registered while a write was in flight")
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, writer.Commit().Error)
	select {
	case err := <-registered:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("never registered")
	}
}
