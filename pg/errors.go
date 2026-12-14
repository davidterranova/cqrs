package pg

import "errors"

var (
	// ErrInvalidSchemaName is returned for a schema name that is not an accepted Postgres identifier.
	ErrInvalidSchemaName = errors.New("invalid schema name")
	// ErrInvalidMigrationKey is returned for a migration set key that cannot name a history table.
	ErrInvalidMigrationKey = errors.New("invalid migration set key")
	// ErrInvalidConnString is returned when the connection string cannot be parsed.
	// The parser error is dropped on purpose: it could quote the connection string.
	ErrInvalidConnString = errors.New("invalid connection string")
	// ErrDirtyMigration is returned when an earlier run of a migration set failed midway.
	ErrDirtyMigration = errors.New("migration set is dirty")
)
