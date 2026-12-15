package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// DefaultSchema is the schema used when an application gives an empty name.
const DefaultSchema = "eventstore"

// maxIdentifierLen is the Postgres limit for an identifier, in bytes.
const maxIdentifierLen = 63

// ResolveSchema returns the schema to use for name: DefaultSchema for an empty name, name otherwise.
// A name must start with a lowercase letter or an underscore, contain only lowercase letters,
// digits and underscores, and be at most 63 bytes long, else the error wraps ErrInvalidSchemaName.
// Every schema name must go through it before it reaches SQL.
func ResolveSchema(name string) (string, error) {
	if name == "" {
		return DefaultSchema, nil
	}

	if problem := identifierProblem(name, maxIdentifierLen); problem != "" {
		return "", fmt.Errorf("%w: %q: %s", ErrInvalidSchemaName, name, problem)
	}

	return name, nil
}

// identifierProblem says why name is not a lowercase unquoted identifier of at most maxLen bytes,
// or returns "" when it is one.
func identifierProblem(name string, maxLen int) string {
	if name == "" {
		return "empty"
	}
	if len(name) > maxLen {
		return fmt.Sprintf("%d bytes, the limit is %d", len(name), maxLen)
	}

	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLetter && c != '_' && (!isDigit || i == 0) {
			return "must start with a lowercase letter or underscore, then hold only lowercase letters, digits and underscores"
		}
	}

	return ""
}

// CreateSchema creates the schema if it is missing. An empty name means DefaultSchema.
// A schema that exists is left alone, so the role needs no CREATE privilege on the database then.
// It is the first step of Migrations.Setup, for an application that sets up the database by hand.
func CreateSchema(ctx context.Context, cfg DBConfig, schema string) (err error) {
	schema, err = ResolveSchema(schema)
	if err != nil {
		return err
	}

	sess, err := openSession(ctx, cfg, schema)
	if err != nil {
		return err
	}
	defer closeSession(sess, &err)

	if err := sess.lock(ctx); err != nil {
		return fmt.Errorf("lock schema %q: %w", schema, err)
	}
	defer unlockSession(sess, &err)

	return sess.createSchema(ctx, schema)
}

func (s *session) createSchema(ctx context.Context, schema string) error {
	var exists bool
	err := s.conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)`, schema).Scan(&exists)
	if err != nil {
		return fmt.Errorf("look up schema %q: %w", schema, err)
	}
	if exists {
		return nil
	}

	// the name was checked by ResolveSchema; Sanitize quotes it anyway
	_, err = s.conn.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize())
	if err != nil {
		return fmt.Errorf("create schema %q: %w", schema, err)
	}

	return nil
}
