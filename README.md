# CQRS
Generic Eventsourcing / CQRS implementation in Go.
For the sack of the example, we just go through a CRUD use case.
Feel free to implement the read model with the appropriate database architecture
that matches your usecase.

The code below is the program in [examples/group](./examples/group): a `Group` aggregate, its two events,
the create command and an in-memory read model, wired together. Run it with `go run ./examples/group`.
Each code block is the content of one file of the program, without its `package` and `import` lines.

Contributing: see [CLAUDE.md](./CLAUDE.md) for the repository conventions (layout, tests, checks).

## Write model: creating a new aggregate

1. Define a new struct that embed `eventsourcing.AggregateBase` (`group.go`)

```go
const GroupAggregateType eventsourcing.AggregateType = "group"

// Group is the aggregate root
type Group struct {
	*eventsourcing.AggregateBase[Group]

	// it has a name property that is private to make sure it is only updated
	// through domain events
	name string
}

// NewGroup creates a new Group aggregate
func NewGroup() *Group {
	return &Group{
		AggregateBase: eventsourcing.NewAggregateBase[Group](uuid.Nil, 0),
	}
}

// AggregateType is required to implement the Aggregate interface
func (g Group) AggregateType() eventsourcing.AggregateType {
	return GroupAggregateType
}

// Name makes the name property accessible
func (g Group) Name() string {
	return g.name
}
```

2. Define and register events (`events.go`)

The command handler numbers the events a command returns, in order: from 0 for a new aggregate,
from the current version + 1 for an existing one. It also sets the rest of the event base before
applying the events: a new event id, the issue time (UTC), the aggregate type of the aggregate,
the aggregate id and the issuer of the command, and the event type of the registration of the event's Go type.
A command therefore returns events built from their payload only: embed `eventsourcing.EventBase[T]` by value,
return pointers (`&EvtGroupNameSet{Name: name}`), and register the Go type under one event type.
An event is registered with its event type and a sample of the event's Go type (a pointer, no factory):
`cqrs.EventRegistration{Type: eventType, Sample: &EvtX{}}` in the configuration of `cqrs.New` (see "Wiring"),
or `registry.Register(eventType, &EvtX{})` when you wire by hand. `New` and `Register` return an error wrapping
`ErrEventAlreadyRegistered` when the event type or the Go type is already registered, and one wrapping
`ErrInvalidConfig` when the sample is not a pointer to a struct that embeds `EventBase` by value.
A command that returns an unregistered event fails with `ErrUnknownEventType`.

```go
const (
	EvtTypeGroupCreated eventsourcing.EventType = "group.created"
	EvtTypeGroupNameSet eventsourcing.EventType = "group.name-set"
)

// registrations lists the events so they can be hydrated from the event store
// and so the command handler finds the event type of the events a command returns
func registrations() []cqrs.EventRegistration[Group] {
	return []cqrs.EventRegistration[Group]{
		{Type: EvtTypeGroupCreated, Sample: &EvtGroupCreated{}},
		{Type: EvtTypeGroupNameSet, Sample: &EvtGroupNameSet{}},
	}
}

// EvtGroupCreated is emitted when a group is created
type EvtGroupCreated struct {
	// the base (event id, type, aggregate id, issuer, ..) is set by the command handler
	eventsourcing.EventBase[Group]
}

// Apply performs the changes on the aggregate
func (e EvtGroupCreated) Apply(g *Group) error {
	// helper to define the aggregate base properties (created_at, ..)
	// on creation event we call init instead of process
	g.Init(e)

	return nil
}

// EvtGroupNameSet is emitted when name is set
type EvtGroupNameSet struct {
	eventsourcing.EventBase[Group]
	// Name is the new name of the group
	//! Make sure to have all the properties of the event exported
	//! or they will not be marshalled / unmarshalled properly
	Name string
}

func (e EvtGroupNameSet) Apply(g *Group) error {
	// helper to define the aggregate base properties (modified_at, ..)
	g.Process(e)
	// update the aggregate name
	g.name = e.Name

	return nil
}
```

3. Create use case (`create.go`)

```go
// cmdCreate is the command to create a new group
type cmdCreate struct {
	// to make cmdCreate a command
	eventsourcing.CommandBase[Group]
	// Name the property of the command
	Name string
}

// CreateHandler is the usecase handler
type CreateHandler struct {
	commandHandler eventsourcing.CommandHandler[Group]
}

func NewCreateHandler(commandHandler eventsourcing.CommandHandler[Group]) CreateHandler {
	return CreateHandler{
		commandHandler: commandHandler,
	}
}

func (h CreateHandler) Create(ctx context.Context, issuer eventsourcing.User, name string) (*Group, error) {
	// let's validate the command
	if name == "" {
		log.Error().Msg("create: invalid command")
		return nil, errors.New("create: name is required")
	}

	// aggregate is not loaded from the eventstore at this stage
	// it is cheap to perform any business logic check at this stage
	// like checking if it is possible to create a group for this issuer

	// we should return an error if the command should not be accepted

	return h.commandHandler.HandleCommand(
		ctx,
		cmdCreate{
			CommandBase: eventsourcing.NewCommandBase[Group](
				uuid.New(), // new aggregate id
				issuer,     // tracking who did create that group
			),
			Name: name,
		},
	)
}

// Apply returns a list of events that should be emitted when the command is applied
func (c cmdCreate) Apply(aggregate *Group) ([]eventsourcing.Event[Group], error) {
	// aggregate is at this stage loaded from write model (eventstore)
	// more advanced business logic involving the aggregate itself
	// should be done here

	return []eventsourcing.Event[Group]{
		// the new group is created
		&EvtGroupCreated{},
		// the name is set
		&EvtGroupNameSet{Name: c.Name},
	}, nil
}
```

At this point we have an event sourcing system for creating groups

## Read model: handling events

The following is a generic read model implementation that suits development and tests purposes.
The generic read model can also be used in combination with proper database implementation
for scaffolding purposes but should ideally be replaced by a custom implementation
to decrease the number of round trips and queries to the database.

1. Create a new read model (in memory for the example, relying on the generic one from the library) (`readmodel.go`)

```go
type GroupQuery struct {
	id *uuid.UUID
}

func NewGroupQuery(id *uuid.UUID) GroupQuery {
	return GroupQuery{
		id: id,
	}
}

func (q GroupQuery) Id() *uuid.UUID {
	return q.id
}

type inMemoryReadModel struct {
	rm *readmodel.InMemoryReadModel[Group]
}

// NewInMemoryReadModel wraps the read model built by cqrs.New
func NewInMemoryReadModel(rm *readmodel.InMemoryReadModel[Group]) *inMemoryReadModel {
	return &inMemoryReadModel{rm: rm}
}

func (l *inMemoryReadModel) Find(ctx context.Context, query GroupQuery) ([]*Group, error) {
	return l.rm.Find(ctx, aggregateMatcher(query))
}

func (l *inMemoryReadModel) Get(ctx context.Context, query GroupQuery) (*Group, error) {
	return l.rm.Get(ctx, aggregateMatcher(query))
}

// aggregateMatcher is a helper function to build the aggregate matcher based on the query
// in a database scenario it would be used to build the where clause
func aggregateMatcher(query GroupQuery) readmodel.AggregateMatcher[Group] {
	// a query without id matches every group
	return readmodel.AggregateMatcherAnd[Group](
		readmodel.AggregateMatcherAggregateId[Group](query.Id()),
	)
}
```

2. Create the list use case (`list.go`)

```go
type GroupReadModel interface {
	Find(ctx context.Context, query GroupQuery) ([]*Group, error)
	Get(ctx context.Context, query GroupQuery) (*Group, error)
}

type ListHandler struct {
	groupReadModel GroupReadModel
}

func NewListHandler(groupReadModel GroupReadModel) ListHandler {
	return ListHandler{
		groupReadModel: groupReadModel,
	}
}

func (h ListHandler) List(ctx context.Context, issuedBy eventsourcing.User, query GroupQuery) ([]*Group, error) {
	// TODO: check if possible to list groups for this issuer
	return h.groupReadModel.Find(ctx, query)
}
```

## Wiring

`cqrs.New(ctx, cqrs.Config[T]{...})` builds, for one aggregate type, the event registry, the event store,
the command handler and, when `ReadModel` is set, the in-memory read model and its projector.
The aggregate type is taken from `T` (through `AggregateFactory`). The configuration takes the event repository,
an optional user factory, the aggregate factory, the event registrations, the cache options and the read model.
An invalid configuration returns an error wrapping `eventsourcing.ErrInvalidConfig` that names the field.
The admin app is built from the result: `admin.NewApp(stack)`.
The individual constructors stay exported for custom wiring.

The users come from `eventsourcing.UUIDUser`, a user identified by a UUID and stored as its canonical text
(`eventsourcing.NewUUIDUser(id)`, `eventsourcing.UUIDUserFactory`). When `UserFactory` is not set, `cqrs.New` uses
`eventsourcing.UUIDUserFactory`; loading events whose issuer is not a UUID then fails, and the application must set its
own `UserFactory`. Applications that need more attributes implement `eventsourcing.User` themselves.

Wire the write model and the read model, create a group and read it back (`main.go`)

```go
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	group, err := run(ctx, "my group")
	cancel()
	if err != nil {
		log.Fatal().Err(err).Msg("run failed")
	}

	fmt.Printf("group %s is named %q\n", group.AggregateId(), group.Name())
}

// run wires the write model and the read model, creates a group
// and reads it back from the read model
func run(ctx context.Context, name string) (*Group, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// one call wires the write model (events stored in memory) and the read model: New starts a projector,
	// which applies each saved event to the read model until ctx is done
	stack, err := cqrs.New(ctx, cqrs.Config[Group]{
		Repository:       eventrepository.NewInMemoryEventRepository(),
		AggregateFactory: NewGroup,
		Events:           registrations(),
		ReadModel:        &cqrs.ReadModelConfig{Created: EvtTypeGroupCreated},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the group stack: %w", err)
	}

	issuer := eventsourcing.UUIDUserFactory()
	group, err := NewCreateHandler(stack.CommandHandler).Create(ctx, issuer, name)
	if err != nil {
		return nil, fmt.Errorf("failed to create group: %w", err)
	}

	groups := NewInMemoryReadModel(stack.ReadModel)

	return waitForGroup(ctx, NewListHandler(groups), issuer, group.AggregateId(), name)
}

// waitForGroup polls the read model until it holds the group with that name:
// the read model is eventually consistent
func waitForGroup(ctx context.Context, list ListHandler, issuer eventsourcing.User, id uuid.UUID, name string) (*Group, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		groups, err := list.List(ctx, issuer, NewGroupQuery(&id))
		if err != nil {
			return nil, fmt.Errorf("failed to list groups: %w", err)
		}
		if len(groups) == 1 && groups[0].Name() == name {
			return groups[0], nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("group %s not in the read model: %w", id, ctx.Err())
		case <-ticker.C:
		}
	}
}
```

## Deliveries

A read model is fed by a **consumer**: a name and an aggregate type, registered in the database of the events.
Saving an event also saves, in the same transaction, one delivery of it for each consumer of its aggregate type.
A projector (`eventsourcing.NewProjector`, then `go projector.Run(ctx)`) claims the deliveries and passes each
event to its handler; the delivery is removed only once the handler returns no error.

- **At least once**: write the read model and the version applied to the aggregate in one transaction, and ignore
  the versions already applied.
- **Order**: by version within an aggregate, none between aggregates. A handler must cope, for example, with a
  reference to an aggregate it has not received yet.
- **Workers**: several projectors of one consumer, in one process or many, share the work.
- **Failures**: a failed event is retried with the backoff of its `RetryPolicy` and holds back the later events of
  its aggregate, not the other aggregates. With `MaxAttempts`, it is then marked failed and kept.
- **A new consumer** receives the events saved from its registration on; `Backfill` queues the stored ones too.
  Backfill it before starting its projector.
- **Rebuild**: `Pause` the consumer, empty the read model and the versions it recorded, then `Backfill`, which
  resumes it.
- **Operations**: `Stats` gives the pending and failed deliveries and the age of the oldest pending one,
  `RetryFailed` retries what was given up, `Unregister` removes a consumer. Unregister those no projector runs
  any more: their deliveries pile up.
- **Again**: `POST /v1/aggregates/{aggregate_id}:republish` (or `Requeue`) delivers the events of an aggregate once
  more, failed ones included.

The read model of `cqrs.New` is in memory: `New` first fills it from the stored events. Processes sharing a
consumer name share the deliveries, so give each replica its own `ReadModelConfig.Consumer`.

## Unique values

Read models are updated too late to reject a duplicate. An event that implements `eventsourcing.UniqueClaimer`
takes a `(scope, value)` for its aggregate in the transaction that saves it, so the command fails with
`ErrUniqueValueTaken` when another aggregate holds it. `eventsourcing.UniqueReleaser` gives values back: a change
of value releases the old one and claims the new one in one event, and a deletion releases it. Values are stored
outside the events and matched exactly: normalise them first, and give a keyed hash for personal data.

## Reading from the write model

Read models lag behind writes. When one aggregate must be current, `stack.CommandHandler.ReadAggregate(ctx, id)`
rebuilds it from its stored events, or returns `ErrAggregateNotFound`. It costs a query and a replay at each call,
and answers by id only.

## Integrating into an existing service

The program in [examples/service](./examples/service) adds the library to a service that already has a Postgres
database: two aggregate types (`Book` and `Member`) share one repository, on a schema of their own, and their admin
APIs are served by one router. As above, each code block is the content of one file, without its `package` and
`import` lines. Run it with `POSTGRES_NAME` and `POSTGRES_CONN_STRING` set (`go run ./examples/service`).
Its integration test (`go test --tags=integration ./examples/service`) runs it against the Postgres of
`docker-compose.yml`.

### Postgres setup

`pg.Setup(ctx, cfg, schema)` creates the schema when it is missing, then applies the library migrations in it.
Each migration set keeps its history in its own table, `schema_migrations_<key>` (`schema_migrations_eventsourcing`
for the library), in that schema: it does not touch the `schema_migrations` table of your own migration tool.
An empty schema name means `pg.DefaultSchema` (`eventstore`); a name must be a lowercase identifier, else the error
wraps `pg.ErrInvalidSchemaName`. It is safe to call at every start, and from several instances at once.
`eventrepository.NewPGEventRepository(db, schema)` then reads and writes the tables of that schema, whatever the
`search_path` of the connection. Give it the same schema as `pg.Setup`.

If you would rather not let the library set up the database, the manual alternatives are:

- **Create the schema yourself**: `pg.CreateSchema(ctx, cfg, schema)` does it from code (it leaves an existing schema
  alone, so the role needs no `CREATE` privilege then), or run `CREATE SCHEMA` in your own tooling, and apply the
  migrations with `pg.NewMigrations().Migrate(ctx, cfg, schema)`, which needs the schema to exist.
- **Apply the migration files with your own tool**: they are exported as `pg.EventSourcingFS` (the `library`
  directory). They are schema independent: they create the tables in the first schema of the `search_path` of the
  session that applies them, so set the `search_path` to your schema.

### Several aggregate types

`cqrs.New` wires one aggregate type. Call it once per type, with the same repository: the events of every type
go to the same tables, and each consumer receives the events of its own aggregate type only.

The aggregate of a book (`book.go`)

```go
const (
	BookAggregateType  eventsourcing.AggregateType = "book"
	EvtTypeBookCreated eventsourcing.EventType     = "book.created"
)

// Book is the first aggregate of the service
type Book struct {
	*eventsourcing.AggregateBase[Book]

	title string
}

func NewBook() *Book {
	return &Book{
		AggregateBase: eventsourcing.NewAggregateBase[Book](uuid.Nil, 0),
	}
}

func (b Book) AggregateType() eventsourcing.AggregateType {
	return BookAggregateType
}

func (b Book) Title() string {
	return b.title
}

// EvtBookCreated is emitted when a book is created
type EvtBookCreated struct {
	eventsourcing.EventBase[Book]
	Title string
}

func (e EvtBookCreated) Apply(b *Book) error {
	b.Init(e)
	b.title = e.Title

	return nil
}

func bookEvents() []cqrs.EventRegistration[Book] {
	return []cqrs.EventRegistration[Book]{
		{Type: EvtTypeBookCreated, Sample: &EvtBookCreated{}},
	}
}

// cmdCreateBook is the command to create a book
type cmdCreateBook struct {
	eventsourcing.CommandBase[Book]
	Title string
}

func (c cmdCreateBook) Apply(aggregate *Book) ([]eventsourcing.Event[Book], error) {
	return []eventsourcing.Event[Book]{&EvtBookCreated{Title: c.Title}}, nil
}

func createBook(ctx context.Context, handler eventsourcing.CommandHandler[Book], issuer eventsourcing.User, title string) (*Book, error) {
	if title == "" {
		return nil, errors.New("create book: title is required")
	}

	return handler.HandleCommand(ctx, cmdCreateBook{
		CommandBase: eventsourcing.NewCommandBase[Book](uuid.New(), issuer),
		Title:       title,
	})
}
```

The aggregate of a member (`member.go`)

```go
const (
	MemberAggregateType  eventsourcing.AggregateType = "member"
	EvtTypeMemberCreated eventsourcing.EventType     = "member.created"
)

// Member is the second aggregate of the service
type Member struct {
	*eventsourcing.AggregateBase[Member]

	name  string
	email string
}

func NewMember() *Member {
	return &Member{
		AggregateBase: eventsourcing.NewAggregateBase[Member](uuid.Nil, 0),
	}
}

func (m Member) AggregateType() eventsourcing.AggregateType {
	return MemberAggregateType
}

func (m Member) Name() string {
	return m.name
}

func (m Member) Email() string {
	return m.email
}

// EvtMemberCreated is emitted when a member is created
type EvtMemberCreated struct {
	eventsourcing.EventBase[Member]
	Name  string
	Email string
}

func (e EvtMemberCreated) Apply(m *Member) error {
	m.Init(e)
	m.name = e.Name
	m.email = e.Email

	return nil
}

// UniqueClaims makes the save fail when another member has the email.
func (e EvtMemberCreated) UniqueClaims() []eventsourcing.UniqueValue {
	// matched exactly, so normalised first; for real personal data, use a keyed hash
	hash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(e.Email))))

	return []eventsourcing.UniqueValue{{Scope: "member.email", Value: hex.EncodeToString(hash[:])}}
}

func memberEvents() []cqrs.EventRegistration[Member] {
	return []cqrs.EventRegistration[Member]{
		{Type: EvtTypeMemberCreated, Sample: &EvtMemberCreated{}},
	}
}

// cmdCreateMember is the command to create a member
type cmdCreateMember struct {
	eventsourcing.CommandBase[Member]
	Name  string
	Email string
}

func (c cmdCreateMember) Apply(aggregate *Member) ([]eventsourcing.Event[Member], error) {
	return []eventsourcing.Event[Member]{&EvtMemberCreated{Name: c.Name, Email: c.Email}}, nil
}

func createMember(ctx context.Context, handler eventsourcing.CommandHandler[Member], issuer eventsourcing.User, name, email string) (*Member, error) {
	if name == "" || email == "" {
		return nil, errors.New("create member: name and email are required")
	}

	return handler.HandleCommand(ctx, cmdCreateMember{
		CommandBase: eventsourcing.NewCommandBase[Member](uuid.New(), issuer),
		Name:        name,
		Email:       email,
	})
}
```

### Admin APIs on one router

`adminhttp.New(router, app)` registers `/v1/aggregates/{aggregate_id}`, `/v1/aggregates/{aggregate_id}:republish`
and `/v1/events` on the router for one aggregate type, with paths that cannot be changed.
**Do not mount two admin APIs on the same router without a prefix**: the second registers the same paths, gorilla/mux
serves the first match, so every request reaches the first aggregate type and the second API is unreachable.
Give each its own prefix, with a subrouter (`root.PathPrefix("/books").Subrouter()`). The paths of
[`events.v1.oas.yaml`](./admin/adapters/http/openapi/events.v1.oas.yaml) are relative to that prefix:
`GET /books/v1/events` and `GET /members/v1/events`.

`/v1/events` lists the events of every aggregate type in the repository, whichever API it is called on, unless it is
filtered: pass `aggregate_type=book` to get the events of the books only.

The wiring, the admin routers and the program (`main.go`)

```go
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
	_, err = createMember(ctx, svc.members.CommandHandler, issuer, "Ada", "ada@example.com")
	// the email is unique: from the second start on, Ada is already there
	if err != nil && !errors.Is(err, eventsourcing.ErrUniqueValueTaken) {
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
// and mounts their admin APIs on one router. ctx bounds what they start.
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

	// one cqrs.New call per aggregate type
	books, err := cqrs.New(ctx, cqrs.Config[Book]{
		Repository:       repo,
		AggregateFactory: NewBook,
		Events:           bookEvents(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the book stack: %w", err)
	}

	members, err := cqrs.New(ctx, cqrs.Config[Member]{
		Repository:       repo,
		AggregateFactory: NewMember,
		Events:           memberEvents(),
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
```

![event sourcing approach](./doc/eventsourcing.png)
