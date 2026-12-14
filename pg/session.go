package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"sync"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// undefinedTable is the Postgres error code of a query on a table that does not exist.
const undefinedTable = "42P01"

// session is one connection whose search_path is the schema being set up,
// and the advisory lock that serialises the setups of that schema.
type session struct {
	db   *sql.DB
	conn *sql.Conn

	lockID int64

	mu    sync.Mutex
	depth int
}

// openSession connects with search_path set to schema, whatever the connection string says.
// The errors never carry the connection string.
func openSession(ctx context.Context, cfg DBConfig, schema string) (*session, error) {
	pgxCfg, err := pgx.ParseConfig(string(cfg.ConnString))
	if err != nil {
		return nil, ErrInvalidConnString
	}
	pgxCfg.RuntimeParams["search_path"] = schema

	db := stdlib.OpenDB(*pgxCfg)

	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("connect to database: %w", err), db.Close())
	}

	return &session{
		db:     db,
		conn:   conn,
		lockID: lockID(schema),
	}, nil
}

// lockID derives the advisory lock key of a schema. Advisory locks are per database.
func lockID(schema string) int64 {
	return int64(crc32.ChecksumIEEE([]byte("github.com/davidterranova/cqrs/pg:" + schema)))
}

func (s *session) close() error {
	return errors.Join(s.conn.Close(), s.db.Close())
}

// lock takes the advisory lock of the schema, waiting for another session to release it.
// It can be called again by the session that holds it: each call needs its unlock.
func (s *session) lock(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.depth == 0 {
		if _, err := s.conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, s.lockID); err != nil {
			return err
		}
	}
	s.depth++

	return nil
}

func (s *session) unlock() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.depth == 0 {
		return database.ErrNotLocked
	}
	s.depth--
	if s.depth > 0 {
		return nil
	}

	// background context: a cancelled caller context must not keep the lock
	_, err := s.conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, s.lockID)

	return err
}

func closeSession(s *session, err *error) {
	if cerr := s.close(); cerr != nil {
		*err = errors.Join(*err, fmt.Errorf("close connection: %w", cerr))
	}
}

func unlockSession(s *session, err *error) {
	if uerr := s.unlock(); uerr != nil {
		*err = errors.Join(*err, fmt.Errorf("unlock schema: %w", uerr))
	}
}

// historyDriver is the golang-migrate database driver of one migration set.
// It runs the migrations on the session, so in the schema of the session, and keeps
// the history in its own table of that schema.
type historyDriver struct {
	*session
	ctx   context.Context
	table string // quoted, with the schema

	insertVersion string // INSERT of one history row on table
}

func newHistoryDriver(ctx context.Context, s *session, schema, table string) *historyDriver {
	quoted := pgx.Identifier{schema, table}.Sanitize()

	return &historyDriver{
		session:       s,
		ctx:           ctx,
		table:         quoted,
		insertVersion: "INSERT INTO " + quoted + " (version, dirty) VALUES ($1, $2)",
	}
}

func (d *historyDriver) ensureTable() error {
	_, err := d.conn.ExecContext(d.ctx, `CREATE TABLE IF NOT EXISTS `+d.table+` (version bigint NOT NULL PRIMARY KEY, dirty boolean NOT NULL)`)
	if err != nil {
		return fmt.Errorf("create history table: %w", err)
	}

	return nil
}

// Open is part of database.Driver. A historyDriver is only built by the package.
func (d *historyDriver) Open(string) (database.Driver, error) {
	return nil, errors.New("Open() cannot be called on the history driver")
}

// Close is part of database.Driver.
func (d *historyDriver) Close() error { return d.close() }

// Lock is part of database.Driver.
func (d *historyDriver) Lock() error { return d.lock(d.ctx) }

// Unlock is part of database.Driver.
func (d *historyDriver) Unlock() error { return d.unlock() }

// Run is part of database.Driver.
func (d *historyDriver) Run(migration io.Reader) error {
	body, err := io.ReadAll(migration)
	if err != nil {
		return fmt.Errorf("read migration: %w", err)
	}

	// no arguments: the whole file goes in one simple-protocol call, several statements allowed
	if _, err := d.conn.ExecContext(d.ctx, string(body)); err != nil {
		return database.Error{OrigErr: err, Err: "migration failed", Query: body}
	}

	return nil
}

// SetVersion is part of database.Driver.
func (d *historyDriver) SetVersion(version int, dirty bool) (err error) {
	tx, err := d.conn.BeginTx(d.ctx, nil)
	if err != nil {
		return fmt.Errorf("begin history update: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()

	if _, err = tx.ExecContext(d.ctx, `TRUNCATE `+d.table); err != nil {
		return fmt.Errorf("clear history: %w", err)
	}

	if version >= 0 || (version == database.NilVersion && dirty) {
		if _, err = tx.ExecContext(d.ctx, d.insertVersion, version, dirty); err != nil {
			return fmt.Errorf("record version %d: %w", version, err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit history update: %w", err)
	}

	return nil
}

// Version is part of database.Driver.
func (d *historyDriver) Version() (version int, dirty bool, err error) {
	err = d.conn.QueryRowContext(d.ctx, `SELECT version, dirty FROM `+d.table+` LIMIT 1`).Scan(&version, &dirty)

	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return database.NilVersion, false, nil
	case errors.As(err, &pgErr) && pgErr.Code == undefinedTable:
		return database.NilVersion, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("read history: %w", err)
	}

	return version, dirty, nil
}

// Drop is part of database.Driver. The library never drops a schema.
func (d *historyDriver) Drop() error {
	return errors.New("Drop() is not supported")
}
