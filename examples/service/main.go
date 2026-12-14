package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/admin"
	adminhttp "github.com/davidterranova/cqrs/admin/adapters/http"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/davidterranova/cqrs/pg"
	"github.com/davidterranova/cqrs/xhttp"
	"github.com/gorilla/mux"
	"github.com/kelseyhightower/envconfig"
	"github.com/rs/zerolog/log"
)

// schema is the Postgres schema that holds the tables of the library, next to the tables of the service
const schema = "library"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx)
	stop()
	if err != nil {
		log.Fatal().Err(err).Msg("service failed")
	}
}

func serve(ctx context.Context) error {
	// POSTGRES_NAME and POSTGRES_CONN_STRING: the connection string is a secret, it is never logged
	var cfg pg.DBConfig
	if err := envconfig.Process("POSTGRES", &cfg); err != nil {
		return fmt.Errorf("failed to read the database configuration: %w", err)
	}

	svc, err := run(ctx, cfg, schema)
	if err != nil {
		return err
	}

	issuer := eventsourcing.UUIDUserFactory()
	if _, err := createBook(ctx, svc.books.CommandHandler, issuer, "Dune"); err != nil {
		return fmt.Errorf("failed to create book: %w", err)
	}
	if _, err := createMember(ctx, svc.members.CommandHandler, issuer, "Ada", "ada@example.com"); err != nil {
		return fmt.Errorf("failed to create member: %w", err)
	}

	// GET /books/v1/events lists the events of the books, GET /members/v1/events those of the members
	return xhttp.NewServer(svc.router, xhttp.HTTPConfig{Port: 8080}).Serve(ctx)
}

// service is the wiring of the two aggregate types
type service struct {
	books   *cqrs.Stack[Book]
	members *cqrs.Stack[Member]
	router  *mux.Router
}

// run sets up Postgres in the given schema, wires the two aggregate types over one repository
// and mounts their admin APIs on one router. The publishers run until ctx is done.
func run(ctx context.Context, cfg pg.DBConfig, schema string) (*service, error) {
	// creates the schema when it is missing, then applies the library migrations in it
	if err := pg.Setup(ctx, cfg, schema); err != nil {
		return nil, fmt.Errorf("failed to set up postgres: %w", err)
	}

	db, err := pg.Open(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to open postgres: %w", err)
	}

	// one repository, on that schema, shared by both aggregate types
	repo, err := eventrepository.NewPGEventRepository(db, schema)
	if err != nil {
		return nil, fmt.Errorf("failed to create the event repository: %w", err)
	}

	// one cqrs.New call per aggregate type; each publisher only reads the outbox entries of its own type.
	// With PublisherBackoff false the publisher would poll the database with no pause.
	books, err := cqrs.New(ctx, cqrs.Config[Book]{
		Repository:         repo,
		AggregateFactory:   NewBook,
		Events:             bookEvents(),
		Outbox:             true,
		PublisherBatchSize: 10,
		PublisherBackoff:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the book stack: %w", err)
	}

	members, err := cqrs.New(ctx, cqrs.Config[Member]{
		Repository:         repo,
		AggregateFactory:   NewMember,
		Events:             memberEvents(),
		Outbox:             true,
		PublisherBatchSize: 10,
		PublisherBackoff:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the member stack: %w", err)
	}

	router, err := adminRouter(books, members)
	if err != nil {
		return nil, err
	}

	return &service{books: books, members: members, router: router}, nil
}

// adminRouter mounts the admin API of each aggregate type under its own prefix.
// The routes of the adapter are fixed (/v1/events, ..): on the same router the second API would
// never be reached, since the first registered route wins.
func adminRouter(books *cqrs.Stack[Book], members *cqrs.Stack[Member]) (*mux.Router, error) {
	bookApp, err := admin.NewApp(books)
	if err != nil {
		return nil, fmt.Errorf("failed to build the book admin app: %w", err)
	}

	memberApp, err := admin.NewApp(members)
	if err != nil {
		return nil, fmt.Errorf("failed to build the member admin app: %w", err)
	}

	root := mux.NewRouter()
	adminhttp.New(root.PathPrefix("/books").Subrouter(), bookApp)
	adminhttp.New(root.PathPrefix("/members").Subrouter(), memberApp)

	return root, nil
}
