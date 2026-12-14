//go:build unit

package pg

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/davidterranova/cqrs/xstrings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveSchema(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "empty is the default", in: "", want: DefaultSchema},
		{name: "plain", in: "orders", want: "orders"},
		{name: "underscore first", in: "_orders_2", want: "_orders_2"},
		{name: "63 bytes", in: strings.Repeat("a", 63), want: strings.Repeat("a", 63)},
		{name: "uppercase", in: "Orders", wantErr: true},
		{name: "64 bytes", in: strings.Repeat("a", 64), wantErr: true},
		{name: "digit first", in: "1orders", wantErr: true},
		{name: "dash", in: "my-orders", wantErr: true},
		{name: "space", in: "my orders", wantErr: true},
		{name: "quote", in: `orders"`, wantErr: true},
		{name: "injection", in: "orders;drop", wantErr: true},
		{name: "non ascii", in: "commandé", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveSchema(tt.in)
			if tt.wantErr {
				assert.ErrorIs(t, err, ErrInvalidSchemaName)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMigrationsOrder(t *testing.T) {
	set := fstest.MapFS{"m/000001_x.up.sql": {Data: []byte("SELECT 1;")}}

	t.Run("library first, then sets in the order they were added", func(t *testing.T) {
		m := NewMigrations()
		m.Append("a", "m", set)
		m.Append("b", "m", set)

		assert.Equal(t, []string{EventSourcing, "a", "b"}, m.Keys())
	})

	t.Run("a key added again keeps its position and takes the new files", func(t *testing.T) {
		newer := fstest.MapFS{"n/000001_y.up.sql": {Data: []byte("SELECT 2;")}}

		m := NewMigrations()
		m.Append("a", "m", set)
		m.Append("b", "m", set)
		m.Append("a", "n", newer)

		assert.Equal(t, []string{EventSourcing, "a", "b"}, m.Keys())
		assert.Equal(t, "n", m.sets["a"].path)
		assert.Equal(t, fstest.MapFS(newer), m.sets["a"].fsys)
	})

	t.Run("Keys returns a copy", func(t *testing.T) {
		m := NewMigrations()
		m.Keys()[0] = "changed"

		assert.Equal(t, []string{EventSourcing}, m.Keys())
	})
}

func TestHistoryTable(t *testing.T) {
	assert.NotEqual(t, "schema_migrations", historyTable(EventSourcing))
	assert.NotEqual(t, historyTable("a"), historyTable("b"))
	assert.LessOrEqual(t, len(historyTable(strings.Repeat("k", maxKeyLen))), maxIdentifierLen)
}

// unreachable is a connection string nothing listens on. A setup that rejects its input
// before connecting returns the rejection, not a connection error.
func unreachableConnString() xstrings.SecretString {
	return xstrings.SecretString((&url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword("user", "s3cretpass"),
		Host:     "127.0.0.1:1",
		Path:     "/db",
		RawQuery: "sslmode=disable&connect_timeout=1",
	}).String())
}

func TestSetupRejectsBeforeConnecting(t *testing.T) {
	unreachable := unreachableConnString()
	cfg := DBConfig{ConnString: unreachable}

	t.Run("invalid schema", func(t *testing.T) {
		err := Setup(context.Background(), cfg, "Orders")
		assert.ErrorIs(t, err, ErrInvalidSchemaName)

		err = CreateSchema(context.Background(), cfg, "Orders")
		assert.ErrorIs(t, err, ErrInvalidSchemaName)

		err = NewMigrations().Migrate(context.Background(), cfg, "Orders")
		assert.ErrorIs(t, err, ErrInvalidSchemaName)
	})

	t.Run("invalid key", func(t *testing.T) {
		m := NewMigrations()
		m.Append("Bad-Key", "m", fstest.MapFS{})

		err := m.Setup(context.Background(), cfg, "orders")
		assert.ErrorIs(t, err, ErrInvalidMigrationKey)
	})
}

func TestSetupErrorsKeepTheConnectionStringOut(t *testing.T) {
	t.Run("unreachable database", func(t *testing.T) {
		unreachable := unreachableConnString()
		err := Setup(context.Background(), DBConfig{ConnString: unreachable}, "orders")

		require.Error(t, err)
		assert.NotContains(t, err.Error(), "s3cretpass")
		assert.NotContains(t, err.Error(), string(unreachable))
	})

	t.Run("unparsable connection string", func(t *testing.T) {
		err := CreateSchema(context.Background(), DBConfig{ConnString: "postgres://user:s3cretpass@host:notaport/db"}, "orders")

		assert.ErrorIs(t, err, ErrInvalidConnString)
		assert.NotContains(t, err.Error(), "s3cretpass")
	})
}
