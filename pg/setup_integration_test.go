//go:build integration

package pg_test

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/davidterranova/cqrs/pg"
	"github.com/davidterranova/cqrs/xstrings"
	"github.com/google/uuid"
	"github.com/kelseyhightower/envconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

//go:embed testdata/a/*.sql
var setA embed.FS

//go:embed testdata/b/*.sql
var setB embed.FS

//go:embed testdata/failing/*.sql
var setFailing embed.FS

const libraryHistory = "schema_migrations_eventsourcing"

func TestSetupDefaultSchema(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)

	require.NoError(t, pg.Setup(ctx, cfg, ""))

	assert.True(t, tableExists(t, db, "eventstore", "events"))
	assert.True(t, tableExists(t, db, "eventstore", "events_outbox"))
	assert.False(t, tableExists(t, db, "eventstore", "schema_migrations"))
	assert.True(t, tableExists(t, db, "eventstore", libraryHistory))
	assert.Equal(t, 2, historyVersion(t, db, "eventstore", libraryHistory))

	t.Run("an up to date database is left as it is", func(t *testing.T) {
		require.NoError(t, pg.Setup(ctx, cfg, ""))

		assert.Equal(t, 2, historyVersion(t, db, "eventstore", libraryHistory))
		assert.Equal(t, 1, countRows(t, db, "eventstore", libraryHistory))
	})
}

func TestSetupCustomSchema(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, map[string]string{"search_path": "public"})

	require.NoError(t, pg.Setup(ctx, cfg, "orders"))

	assert.True(t, schemaExists(t, db, "orders"))
	assert.True(t, tableExists(t, db, "orders", "events"))
	assert.True(t, tableExists(t, db, "orders", "events_outbox"))
	assert.False(t, tableExists(t, db, "public", "events"))
	assert.False(t, tableExists(t, db, "public", "events_outbox"))
	assert.False(t, tableExists(t, db, "public", libraryHistory))
	assert.False(t, tableExists(t, db, "orders", "schema_migrations"))
}

func TestSetupIgnoresTheSearchPathOfTheConnection(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, map[string]string{"search_path": "eventstore"})
	_, err := db.Exec(`CREATE SCHEMA eventstore`)
	require.NoError(t, err)

	require.NoError(t, pg.Setup(ctx, cfg, "orders"))

	assert.True(t, tableExists(t, db, "orders", "events"))
	assert.False(t, tableExists(t, db, "eventstore", "events"))
}

func TestSetupInTwoSteps(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)

	require.NoError(t, pg.CreateSchema(ctx, cfg, "orders"))
	assert.True(t, schemaExists(t, db, "orders"))
	assert.False(t, tableExists(t, db, "orders", "events"))

	require.NoError(t, pg.NewMigrations().Migrate(ctx, cfg, "orders"))
	assert.True(t, tableExists(t, db, "orders", "events"))
	assert.True(t, tableExists(t, db, "orders", "events_outbox"))
}

func TestSetupAppliesSetsInOrderWithTheirOwnHistory(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)

	m := pg.NewMigrations()
	m.Append("a", "testdata/a", setA)
	m.Append("b", "testdata/b", setB)

	require.NoError(t, m.Setup(ctx, cfg, "orders"))

	wantVersions := map[string]int{libraryHistory: 2, "schema_migrations_a": 1, "schema_migrations_b": 1}
	for history, version := range wantVersions {
		assert.True(t, tableExists(t, db, "orders", history), history)
		assert.Equal(t, version, historyVersion(t, db, "orders", history), history)
	}
	assert.True(t, tableExists(t, db, "orders", "a_table"))
	assert.True(t, tableExists(t, db, "orders", "b_table"))
}

func TestSetupLeavesTheApplicationHistoryAlone(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)
	_, err := db.Exec(`CREATE SCHEMA orders`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE orders.schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO orders.schema_migrations VALUES (7, false)`)
	require.NoError(t, err)

	require.NoError(t, pg.Setup(ctx, cfg, "orders"))

	assert.Equal(t, 1, countRows(t, db, "orders", "schema_migrations"))
	assert.Equal(t, 7, historyVersion(t, db, "orders", "schema_migrations"))
	assert.True(t, tableExists(t, db, "orders", "events"))
}

func TestSetupUpgradesADatabaseOfThePreviousVersion(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)
	applyFormerMigrations(t, db)

	eventID := uuid.New()
	_, err := db.Exec(`INSERT INTO eventstore.events
		(event_id, event_type, event_issued_by, event_issued_at, aggregate_id, aggregate_type, aggregate_version, event_data)
		VALUES ($1, 'created', 'me', now(), $2, 'test', 0, '{}')`, eventID, uuid.New())
	require.NoError(t, err)

	require.NoError(t, pg.Setup(ctx, cfg, ""))

	assert.Equal(t, 1, countRows(t, db, "eventstore", "events"))
	assert.Equal(t, 2, historyVersion(t, db, "eventstore", libraryHistory))
	assert.Equal(t, 2, historyVersion(t, db, "eventstore", "schema_migrations"), "the former history is not touched")

	repo, err := eventrepository.NewPGEventRepository(openGorm(t, cfg, "public"), "")
	require.NoError(t, err)
	events, err := repo.Get(ctx, eventsourcing.NewEventQuery())
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, eventID, events[0].EventId)
}

func TestSetupConcurrently(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)

	m := pg.NewMigrations()
	m.Append("a", "testdata/a", setA)

	const workers = 5
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = m.Setup(ctx, cfg, "orders")
		}(i)
	}
	wg.Wait()

	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, 1, countRows(t, db, "orders", libraryHistory))
	assert.Equal(t, 2, historyVersion(t, db, "orders", libraryHistory))
	assert.Equal(t, 1, historyVersion(t, db, "orders", "schema_migrations_a"))
}

func TestSetupFailedMigration(t *testing.T) {
	ctx := context.Background()
	cfg, db := newDatabase(t, nil)

	m := pg.NewMigrations()
	m.Append("failing", "testdata/failing", setFailing)

	err := m.Setup(ctx, cfg, "orders")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"failing"`)
	assert.Contains(t, err.Error(), "version 3")
	assert.Equal(t, 3, historyVersion(t, db, "orders", "schema_migrations_failing"), "the history records the failed version")

	t.Run("the next run reports the failed version and applies nothing", func(t *testing.T) {
		err := m.Setup(ctx, cfg, "orders")

		assert.ErrorIs(t, err, pg.ErrDirtyMigration)
		assert.Contains(t, err.Error(), "version 3")
		assert.False(t, tableExists(t, db, "orders", "failing_three"))
	})
}

func TestSetupRoleWithoutCreateOnTheDatabase(t *testing.T) {
	ctx := context.Background()
	role := newRole(t)
	cfg, db := newDatabase(t, nil)
	roleCfg := cfg
	roleCfg.ConnString = withUser(t, cfg.ConnString, role, "pw")

	t.Run("an existing schema is used", func(t *testing.T) {
		_, err := db.Exec(`CREATE SCHEMA orders`)
		require.NoError(t, err)
		_, err = db.Exec(fmt.Sprintf(`GRANT ALL ON SCHEMA orders TO %s`, role))
		require.NoError(t, err)

		require.NoError(t, pg.Setup(ctx, roleCfg, "orders"))

		assert.True(t, tableExists(t, db, "orders", "events"))
	})

	t.Run("a missing schema is an error that names it, and nothing is created", func(t *testing.T) {
		err := pg.Setup(ctx, roleCfg, "invoices")

		require.Error(t, err)
		assert.Contains(t, err.Error(), `"invoices"`)
		assert.False(t, schemaExists(t, db, "invoices"))
		assert.False(t, tableExists(t, db, "invoices", "events"))
	})
}

func TestStacksOnDifferentSchemasAreIndependent(t *testing.T) {
	ctx := context.Background()
	cfg, _ := newDatabase(t, map[string]string{"search_path": "public"})

	require.NoError(t, pg.Setup(ctx, cfg, "a"))
	require.NoError(t, pg.Setup(ctx, cfg, "b"))

	repoA, err := eventrepository.NewPGEventRepository(openGorm(t, cfg, "public"), "a")
	require.NoError(t, err)
	repoB, err := eventrepository.NewPGEventRepository(openGorm(t, cfg, "public"), "b")
	require.NoError(t, err)

	event := eventsourcing.EventInternal{
		EventId:       uuid.New(),
		EventType:     "created",
		EventIssuedBy: "me",
		EventData:     []byte(`{}`),
		AggregateId:   uuid.New(),
		AggregateType: "test",
	}
	require.NoError(t, repoA.Save(ctx, true, event))

	query := eventsourcing.NewEventQuery(eventsourcing.EventQueryWithAggregateType("test"))

	inA, err := repoA.Get(ctx, query)
	require.NoError(t, err)
	assert.Len(t, inA, 1)

	inB, err := repoB.Get(ctx, query)
	require.NoError(t, err)
	assert.Empty(t, inB)

	unpublished, err := repoA.GetUnpublished(ctx, "test", 10)
	require.NoError(t, err)
	assert.Len(t, unpublished, 1)
	require.NoError(t, repoA.MarkAs(ctx, eventsourcing.Published, unpublished...))
}

func TestNewPGEventRepositoryRejectsAnInvalidSchema(t *testing.T) {
	_, err := eventrepository.NewPGEventRepository(nil, "Orders")

	assert.ErrorIs(t, err, pg.ErrInvalidSchemaName)
}

// --- helpers

func adminConfig(t *testing.T) pg.DBConfig {
	t.Helper()

	var cfg pg.DBConfig
	if err := envconfig.Process("POSTGRES", &cfg); err != nil {
		cfg = pg.DBConfig{
			ConnString: "postgres://postgres:password@127.0.0.1:5435/cqrs?sslmode=disable&search_path=eventstore",
		}
	}

	return cfg
}

func openSQL(t *testing.T, connString string) *sql.DB {
	t.Helper()

	db, err := sql.Open("pgx", connString)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })

	return db
}

// newDatabase creates an empty database for the test, dropped at its end, and returns the config
// to reach it, with the given query parameters (the search_path of the admin config is dropped).
func newDatabase(t *testing.T, params map[string]string) (pg.DBConfig, *sql.DB) {
	t.Helper()

	admin := adminConfig(t)
	adminDB := openSQL(t, string(admin.ConnString))

	name := "cqrs_test_" + uuid.NewString()[:8] // hex digits only
	_, err := adminDB.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := adminDB.Exec(`DROP DATABASE IF EXISTS ` + name + ` WITH (FORCE)`)
		assert.NoError(t, err)
	})

	u, err := url.Parse(string(admin.ConnString))
	require.NoError(t, err)
	u.Path = "/" + name
	q := u.Query()
	q.Del("search_path")
	for k, v := range params {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()

	cfg := admin
	cfg.ConnString = xstrings.SecretString(u.String())

	return cfg, openSQL(t, u.String())
}

func newRole(t *testing.T) string {
	t.Helper()

	adminDB := openSQL(t, string(adminConfig(t).ConnString))
	role := "cqrs_role_" + uuid.NewString()[:8]
	_, err := adminDB.Exec(fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD 'pw'`, role))
	require.NoError(t, err)
	// registered before the database: runs after it is dropped
	t.Cleanup(func() {
		_, err := adminDB.Exec(`DROP ROLE IF EXISTS ` + role)
		assert.NoError(t, err)
	})

	return role
}

func withUser(t *testing.T, connString xstrings.SecretString, user, password string) xstrings.SecretString {
	t.Helper()

	u, err := url.Parse(string(connString))
	require.NoError(t, err)
	u.User = url.UserPassword(user, password)

	return xstrings.SecretString(u.String())
}

func openGorm(t *testing.T, cfg pg.DBConfig, searchPath string) *gorm.DB {
	t.Helper()

	u, err := url.Parse(string(cfg.ConnString))
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", searchPath)
	u.RawQuery = q.Encode()
	cfg.ConnString = xstrings.SecretString(u.String())

	db, err := pg.Open(cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if assert.NoError(t, err) {
			assert.NoError(t, sqlDB.Close())
		}
	})

	return db
}

// applyFormerMigrations sets up a database the way the previous version did:
// the files of pg/migrations with search_path=eventstore, history in schema_migrations.
func applyFormerMigrations(t *testing.T, db *sql.DB) {
	t.Helper()

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()

	_, err = conn.ExecContext(ctx, `CREATE SCHEMA eventstore; SET search_path TO eventstore`)
	require.NoError(t, err)

	for _, file := range []string{"migrations/000001_create_event_store.up.sql", "migrations/000002_events_outbox.up.sql"} {
		body, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = conn.ExecContext(ctx, string(body))
		require.NoError(t, err, file)
	}

	_, err = conn.ExecContext(ctx, `CREATE TABLE schema_migrations (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL);
		INSERT INTO schema_migrations VALUES (2, false)`)
	require.NoError(t, err)
}

func schemaExists(t *testing.T, db *sql.DB, schema string) bool {
	t.Helper()

	var ok bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, schema).Scan(&ok))

	return ok
}

func tableExists(t *testing.T, db *sql.DB, schema, table string) bool {
	t.Helper()

	var ok bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname = $1 AND tablename = $2)`, schema, table).Scan(&ok))

	return ok
}

func historyVersion(t *testing.T, db *sql.DB, schema, table string) int {
	t.Helper()

	var version int
	var dirty bool
	require.NoError(t, db.QueryRow(fmt.Sprintf(`SELECT version, dirty FROM %s.%s`, schema, table)).Scan(&version, &dirty))

	return version
}

func countRows(t *testing.T, db *sql.DB, schema, table string) int {
	t.Helper()

	var n int
	require.NoError(t, db.QueryRow(fmt.Sprintf(`SELECT count(*) FROM %s.%s`, schema, table)).Scan(&n))

	return n
}
