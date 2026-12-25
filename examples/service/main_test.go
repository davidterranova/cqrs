//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/pg"
	"github.com/google/uuid"
	"github.com/kelseyhightower/envconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type listedEvent struct {
	EventType     string `json:"event_type"`
	AggregateType string `json:"aggregate_type"`
}

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg := testConfig(t)
	testSchema := "example_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	dropSchemaAfter(t, cfg, testSchema)

	svc, err := run(ctx, cfg, testSchema)
	require.NoError(t, err)

	issuer := eventsourcing.UUIDUserFactory()
	book, err := createBook(ctx, svc.books.CommandHandler, issuer, "Dune")
	require.NoError(t, err)
	assert.Equal(t, "Dune", book.Title())

	member, err := createMember(ctx, svc.members.CommandHandler, issuer, "Ada", "ada@example.com")
	require.NoError(t, err)
	assert.Equal(t, "Ada", member.Name())
	assert.Equal(t, "ada@example.com", member.Email())

	t.Run("an email belongs to one member", func(t *testing.T) {
		_, err := createMember(ctx, svc.members.CommandHandler, issuer, "Other Ada", " ADA@example.com")

		require.ErrorIs(t, err, eventsourcing.ErrUniqueValueTaken)
	})

	t.Run("a member is read from the write model", func(t *testing.T) {
		read, err := svc.members.CommandHandler.ReadAggregate(ctx, member.AggregateId())

		require.NoError(t, err)
		assert.Equal(t, "Ada", read.Name())
	})

	t.Run("each prefix lists the events of its aggregate type", func(t *testing.T) {
		books := listEvents(t, svc, "/books/v1/events?aggregate_type=book")
		require.Len(t, books, 1)
		assert.Equal(t, "book.created", books[0].EventType)
		assert.Equal(t, "book", books[0].AggregateType)

		members := listEvents(t, svc, "/members/v1/events?aggregate_type=member")
		require.Len(t, members, 1)
		assert.Equal(t, "member.created", members[0].EventType)
		assert.Equal(t, "member", members[0].AggregateType)
	})

	t.Run("without a filter a prefix lists the events of every aggregate type", func(t *testing.T) {
		assert.Len(t, listEvents(t, svc, "/books/v1/events"), 2)
		assert.Len(t, listEvents(t, svc, "/members/v1/events"), 2)
	})

	t.Run("a route without a prefix is not served", func(t *testing.T) {
		rec := httptest.NewRecorder()
		svc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/events", nil))

		assert.Equal(t, http.StatusNotFound, rec.Code)
	})
}

func TestRunInvalidSchema(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := run(ctx, testConfig(t), "Not-A-Schema")

	require.ErrorIs(t, err, pg.ErrInvalidSchemaName)
}

func TestCreateRequiresAName(t *testing.T) {
	_, err := createBook(context.Background(), nil, eventsourcing.UUIDUserFactory(), "")
	require.Error(t, err)

	_, err = createMember(context.Background(), nil, eventsourcing.UUIDUserFactory(), "", "ada@example.com")
	require.Error(t, err)

	_, err = createMember(context.Background(), nil, eventsourcing.UUIDUserFactory(), "Ada", "")
	require.Error(t, err)
}

func listEvents(t *testing.T, svc *service, target string) []listedEvent {
	t.Helper()

	rec := httptest.NewRecorder()
	svc.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var events []listedEvent
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &events))

	return events
}

// testConfig reads the database of docker-compose.yml from the environment, with the same
// fallback as the other integration tests
func testConfig(t *testing.T) pg.DBConfig {
	t.Helper()

	var cfg pg.DBConfig
	if err := envconfig.Process("POSTGRES", &cfg); err != nil {
		cfg = pg.DBConfig{
			ConnString: "postgres://postgres:password@127.0.0.1:5435/cqrs?sslmode=disable&search_path=eventstore",
		}
	}

	return cfg
}

func dropSchemaAfter(t *testing.T, cfg pg.DBConfig, name string) {
	t.Helper()

	t.Cleanup(func() {
		db, err := pg.Open(cfg)
		require.NoError(t, err)

		// name is hex digits and underscores
		require.NoError(t, db.Exec("DROP SCHEMA IF EXISTS "+name+" CASCADE").Error)

		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})
}
