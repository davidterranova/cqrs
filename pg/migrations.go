package pg

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/rs/zerolog/log"
)

// EventSourcing is the key of the library migration set.
const EventSourcing = "eventsourcing"

const (
	libraryPath = "library"

	historyTablePrefix = "schema_migrations_"
	// maxKeyLen keeps the name of the history table of a set within the Postgres limit.
	maxKeyLen = maxIdentifierLen - len(historyTablePrefix)
)

// EventSourcingFS holds the library migration files (in the library directory).
// They are schema independent: they create the tables in the first schema of the search_path
// of the session that applies them. An application with its own migration tool can apply them
// with search_path set to the schema of its choice.
//
//go:embed library/*.sql
var EventSourcingFS embed.FS

// Migrations is an ordered list of migration sets. Each set keeps its history in a table of its own,
// named after its key, in the schema being set up.
type Migrations struct {
	keys []string
	sets map[string]migrationSet
}

type migrationSet struct {
	fsys fs.FS
	path string
	// baseline, when set, tells which version a database without history of the set already is at.
	baseline baselineFunc
}

type baselineFunc func(ctx context.Context, conn *sql.Conn, schema string) (uint, error)

// NewMigrations returns the list holding the library set only.
func NewMigrations() *Migrations {
	m := &Migrations{sets: map[string]migrationSet{}}
	m.Append(EventSourcing, libraryPath, EventSourcingFS)

	lib := m.sets[EventSourcing]
	lib.baseline = libraryBaseline
	m.sets[EventSourcing] = lib

	return m
}

// Append adds the migration set made of the files in dir of fsys, to be applied after the sets
// already in the list. A key already in the list is replaced, and keeps its position.
// The key must be a lowercase identifier: it names the history table of the set, and it is
// checked when the migrations run.
func (m *Migrations) Append(key string, dir string, fsys fs.FS) {
	if _, ok := m.sets[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.sets[key] = migrationSet{fsys: fsys, path: dir}
}

// Keys returns the keys of the sets, in the order they are applied.
func (m *Migrations) Keys() []string {
	return append([]string(nil), m.keys...)
}

// Setup creates the schema if it is missing, then applies the migrations in it.
// An empty schema means DefaultSchema.
func (m *Migrations) Setup(ctx context.Context, cfg DBConfig, schema string) error {
	schema, err := m.resolve(schema)
	if err != nil {
		return err
	}

	if err := CreateSchema(ctx, cfg, schema); err != nil {
		return err
	}

	return m.migrate(ctx, cfg, schema)
}

// Migrate applies the migrations in the schema, which must exist. An empty schema means DefaultSchema.
// The sets run in the order they were added, each from the version its history table records.
// Several processes may run it at the same time: the others wait, then find the sets applied.
func (m *Migrations) Migrate(ctx context.Context, cfg DBConfig, schema string) error {
	schema, err := m.resolve(schema)
	if err != nil {
		return err
	}

	return m.migrate(ctx, cfg, schema)
}

// Setup creates the schema if it is missing and applies the library migrations in it.
// An empty schema means DefaultSchema.
func Setup(ctx context.Context, cfg DBConfig, schema string) error {
	return NewMigrations().Setup(ctx, cfg, schema)
}

// resolve checks the schema and the keys before anything is sent to the database.
func (m *Migrations) resolve(schema string) (string, error) {
	schema, err := ResolveSchema(schema)
	if err != nil {
		return "", err
	}

	for _, key := range m.keys {
		if problem := identifierProblem(key, maxKeyLen); problem != "" {
			return "", fmt.Errorf("%w: %q: %s", ErrInvalidMigrationKey, key, problem)
		}
	}

	return schema, nil
}

func (m *Migrations) migrate(ctx context.Context, cfg DBConfig, schema string) error {
	for _, key := range m.keys {
		if err := m.sets[key].apply(ctx, cfg, schema, key); err != nil {
			return err
		}
	}

	return nil
}

func historyTable(key string) string {
	return historyTablePrefix + key
}

func (s migrationSet) apply(ctx context.Context, cfg DBConfig, schema, key string) (err error) {
	src, err := newMigrator(s.fsys, s.path)
	if err != nil {
		return fmt.Errorf("read migration set %q: %w", key, err)
	}

	sess, err := openSession(ctx, cfg, schema)
	if err != nil {
		return errors.Join(fmt.Errorf("migration set %q: %w", key, err), src.Close())
	}

	drv := newHistoryDriver(ctx, sess, schema, historyTable(key))
	mg, err := migrate.NewWithInstance("iofs", src, "postgres", drv)
	if err != nil {
		return errors.Join(fmt.Errorf("migration set %q: %w", key, err), src.Close(), sess.close())
	}
	defer func() {
		srcErr, dbErr := mg.Close()
		err = errors.Join(err, srcErr, dbErr)
	}()

	if err := sess.lock(ctx); err != nil {
		return fmt.Errorf("lock schema %q for set %q: %w", schema, key, err)
	}
	defer unlockSession(sess, &err)

	if err := drv.ensureTable(); err != nil {
		return fmt.Errorf("migration set %q: %w", key, err)
	}
	if err := s.adoptExisting(ctx, drv, schema, key); err != nil {
		return err
	}

	return s.up(mg, src, drv, schema, key)
}

// adoptExisting records the version of a database that holds the tables of the set but no history,
// such as one created by the former pg/migrations files, so no migration runs twice.
func (s migrationSet) adoptExisting(ctx context.Context, drv *historyDriver, schema, key string) error {
	if s.baseline == nil {
		return nil
	}

	cur, dirty, err := drv.Version()
	if err != nil {
		return fmt.Errorf("migration set %q: %w", key, err)
	}
	if cur != database.NilVersion || dirty {
		return nil
	}

	version, err := s.baseline(ctx, drv.conn, schema)
	if err != nil {
		return fmt.Errorf("migration set %q: detect existing tables: %w", key, err)
	}
	if version == 0 {
		return nil
	}

	if err := drv.SetVersion(int(version), false); err != nil {
		return fmt.Errorf("migration set %q: record version %d: %w", key, version, err)
	}
	log.Debug().Str("set", key).Uint("version", version).Str("schema", schema).Msg("adopted existing tables")

	return nil
}

func (s migrationSet) up(mg *migrate.Migrate, src source.Driver, drv *historyDriver, schema, key string) error {
	cur, dirty, err := drv.Version()
	if err != nil {
		return fmt.Errorf("migration set %q: %w", key, err)
	}
	if dirty {
		return fmt.Errorf("%w: set %q failed at version %d in schema %q", ErrDirtyMigration, key, cur, schema)
	}

	pending, err := versionsAfter(src, cur)
	if err != nil {
		return fmt.Errorf("list migrations of set %q: %w", key, err)
	}

	for _, version := range pending {
		if err := mg.Migrate(version); err != nil {
			return fmt.Errorf("migration set %q failed at version %d in schema %q: %w", key, version, schema, err)
		}
		log.Debug().Str("set", key).Uint("version", version).Str("schema", schema).Msg("applied migration")
	}

	return nil
}

// versionsAfter lists, in order, the versions of the source that come after cur.
func versionsAfter(src source.Driver, cur int) ([]uint, error) {
	var versions []uint

	next, err := src.First()
	for err == nil {
		if int(next) > cur {
			versions = append(versions, next)
		}
		next, err = src.Next(next)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	return versions, nil
}

// libraryBaseline tells the version of a database whose library tables exist without a history
// of the library set: version 1 has the events table, version 2 adds the outbox.
// It looks at the tables because golang-migrate's schema_migrations may hold the history of
// another set of the application.
func libraryBaseline(ctx context.Context, conn *sql.Conn, schema string) (uint, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT tablename FROM pg_catalog.pg_tables WHERE schemaname = $1 AND tablename IN ('events', 'events_outbox')`, schema)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	found := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return 0, err
		}
		found[name] = true
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	switch {
	case found["events"] && found["events_outbox"]:
		return 2, nil
	case found["events"]:
		return 1, nil
	default:
		return 0, nil
	}
}
