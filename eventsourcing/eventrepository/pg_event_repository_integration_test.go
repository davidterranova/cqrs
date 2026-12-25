//go:build integration

package eventrepository_test

import (
	"context"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/davidterranova/cqrs/pg"
	"github.com/google/uuid"
	"github.com/kelseyhightower/envconfig"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPGEventRepository(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)

	err := db.Exec("TRUNCATE TABLE eventstore.events CASCADE;").Error
	require.NoError(t, err)

	repo, err := eventrepository.NewPGEventRepository(db, "")
	require.NoError(t, err)
	log.Logger = log.Logger.Level(zerolog.InfoLevel)

	firstAggregateId := uuid.New()
	issuedBy := uuid.New().String()
	firstEvents := []eventsourcing.EventInternal{
		{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    issuedBy,
			EventType:        eventsourcing.EventType("created"),
			EventData:        []byte(`{}`),
			AggregateId:      firstAggregateId,
			AggregateType:    "test",
			AggregateVersion: 0,
		},
		{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    issuedBy,
			EventType:        eventsourcing.EventType("name-set"),
			EventData:        []byte(`{"Name": "john"}`),
			AggregateId:      firstAggregateId,
			AggregateType:    "test",
			AggregateVersion: 1,
		},
	}

	secondAggregateId := uuid.New()
	secondEvents := []eventsourcing.EventInternal{
		{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    issuedBy,
			EventType:        eventsourcing.EventType("created"),
			EventData:        []byte(`{}`),
			AggregateId:      secondAggregateId,
			AggregateType:    "test",
			AggregateVersion: 0,
		},
		{
			EventId:          uuid.New(),
			EventIssuedAt:    time.Now().UTC(),
			EventIssuedBy:    issuedBy,
			EventType:        eventsourcing.EventType("name-set"),
			EventData:        []byte(`{"Name": "Luke"}`),
			AggregateId:      secondAggregateId,
			AggregateType:    "test",
			AggregateVersion: 1,
		},
	}

	t.Run("save events", func(t *testing.T) {
		err := repo.Save(ctx, firstEvents...)
		require.NoError(t, err)

		err = repo.Save(ctx, secondEvents...)
		require.NoError(t, err)

		t.Run("find events by aggregateId", func(t *testing.T) {
			events, err := repo.Get(
				ctx,
				eventsourcing.NewEventQuery(
					eventsourcing.EventQueryWithAggregateId(firstAggregateId),
				),
			)
			assert.NoError(t, err)
			assert.Len(t, events, 2)
		})

		t.Run("find events by aggregateType", func(t *testing.T) {
			events, err := repo.Get(
				ctx,
				eventsourcing.NewEventQuery(
					eventsourcing.EventQueryWithAggregateType("test"),
				),
			)
			assert.NoError(t, err)
			assert.Len(t, events, 4)
		})

		t.Run("find events by eventType", func(t *testing.T) {
			events, err := repo.Get(
				ctx,
				eventsourcing.NewEventQuery(
					eventsourcing.EventQueryWithEventType("name-set"),
				),
			)
			assert.NoError(t, err)
			assert.Len(t, events, 2)
		})

		t.Run("find events by multiple criteria", func(t *testing.T) {
			events, err := repo.Get(
				ctx,
				eventsourcing.NewEventQuery(
					eventsourcing.EventQueryWithEventType("name-set"),
					eventsourcing.EventQueryWithAggregateId(secondAggregateId),
				),
			)
			assert.NoError(t, err)
			assert.Len(t, events, 1)
		})
	})
}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()

	var dbCon pg.DBConfig
	err := envconfig.Process("POSTGRES", &dbCon)
	if err != nil {
		dbCon = pg.DBConfig{
			ConnString: "postgres://postgres:password@127.0.0.1:5435/cqrs?sslmode=disable&search_path=eventstore",
		}
	}

	if err := pg.Setup(context.Background(), dbCon, ""); err != nil {
		t.Fatal(err)
	}

	db, err := pg.Open(dbCon)
	if err != nil {
		t.Fatal(err)
	}

	return db
}
