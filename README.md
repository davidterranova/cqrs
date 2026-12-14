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
				uuid.New(),         // new aggregate id
				GroupAggregateType, // aggregate type
				issuer,             // tracking who did create that group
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
the command handler, the event publisher and, when `ReadModel` is set, the in-memory read model.
The aggregate type is taken from `T` (through `AggregateFactory`). The configuration takes the event repository,
the user factory, the aggregate factory, the event registrations, the outbox switch, the cache options,
the publisher batch size and backoff, an optional event stream (an in-memory one is created when there is none,
with `EventStreamBuffer` as its buffer) and the created and deleted event types of the read model.
An invalid configuration returns an error wrapping `eventsourcing.ErrInvalidConfig` that names the field.
With `Outbox`, `cqrs.New` starts the publisher, which runs until `ctx` is done; without `Outbox` it starts none.
Set `ManualPublisher: true` to keep it stopped and start it yourself (`go stack.Publisher.Run(ctx)`).
A publisher runs one loop at a time: `Run` on a running publisher returns at once and logs an error.
The admin app is built from the result: `admin.NewApp(stack)`.
The individual constructors stay exported for custom wiring.

1. A minimal user (`user.go`)

```go
// user is a minimal eventsourcing.User
type user struct {
	id uuid.UUID
}

func newUser() eventsourcing.User {
	return &user{id: uuid.New()}
}

func (u *user) Id() uuid.UUID {
	return u.id
}

// String is how the user is stored with the events
func (u *user) String() string {
	return u.id.String()
}

// FromString restores the user from what String returned
func (u *user) FromString(s string) error {
	id, err := uuid.Parse(s)
	if err != nil {
		return fmt.Errorf("invalid user id: %w", err)
	}
	u.id = id

	return nil
}
```

2. Wire the write model and the read model, create a group and read it back (`main.go`)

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

	// one call wires the write model (events stored in memory, with an outbox to publish them)
	// and the read model (fed from an in-memory event stream); with the outbox, New also starts the publisher,
	// which moves the stored events from the outbox to the stream until ctx is done
	stack, err := cqrs.New(ctx, cqrs.Config[Group]{
		Repository:         eventrepository.NewInMemoryEventRepository(),
		UserFactory:        newUser,
		AggregateFactory:   NewGroup,
		Events:             registrations(),
		Outbox:             true,
		PublisherBatchSize: 10,
		PublisherBackoff:   true,
		EventStreamBuffer:  10,
		ReadModel:          &cqrs.ReadModelConfig{Created: EvtTypeGroupCreated},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to wire the group stack: %w", err)
	}

	issuer := newUser()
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

![event sourcing approach](./doc/eventsourcing.png)
