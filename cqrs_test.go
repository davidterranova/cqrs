//go:build unit

package cqrs_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	counterType eventsourcing.AggregateType = "counter"
	gadgetType  eventsourcing.AggregateType = "gadget"

	evtCounterCreated eventsourcing.EventType = "counter.created"
	evtCounterRenamed eventsourcing.EventType = "counter.renamed"
	evtGadgetCreated  eventsourcing.EventType = "gadget.created"
)

type counter struct {
	*eventsourcing.AggregateBase[counter]
}

func newCounter() *counter {
	return &counter{AggregateBase: eventsourcing.NewAggregateBase[counter](uuid.Nil, 0)}
}

func (counter) AggregateType() eventsourcing.AggregateType { return counterType }

type counterCreated struct {
	eventsourcing.EventBase[counter]
}

func (e counterCreated) Apply(c *counter) error {
	c.Init(e)

	return nil
}

type counterRenamed struct {
	eventsourcing.EventBase[counter]
}

func (e counterRenamed) Apply(c *counter) error {
	c.Process(e)

	return nil
}

type createCounter struct {
	eventsourcing.CommandBase[counter]
}

func (createCounter) Apply(*counter) ([]eventsourcing.Event[counter], error) {
	return []eventsourcing.Event[counter]{&counterCreated{}}, nil
}

type gadget struct {
	*eventsourcing.AggregateBase[gadget]
}

func newGadget() *gadget {
	return &gadget{AggregateBase: eventsourcing.NewAggregateBase[gadget](uuid.Nil, 0)}
}

func (gadget) AggregateType() eventsourcing.AggregateType { return gadgetType }

type gadgetCreated struct {
	eventsourcing.EventBase[gadget]
}

func (e gadgetCreated) Apply(g *gadget) error {
	g.Init(e)

	return nil
}

type createGadget struct {
	eventsourcing.CommandBase[gadget]
}

func (createGadget) Apply(*gadget) ([]eventsourcing.Event[gadget], error) {
	return []eventsourcing.Event[gadget]{&gadgetCreated{}}, nil
}

type user struct{ id uuid.UUID }

func newUser() eventsourcing.User { return &user{id: uuid.New()} }

func (u *user) Id() uuid.UUID  { return u.id }
func (u *user) String() string { return u.id.String() }
func (u *user) FromString(s string) (err error) {
	u.id, err = uuid.Parse(s)

	return err
}

func counterConfig(repo eventsourcing.EventRepository) cqrs.Config[counter] {
	return cqrs.Config[counter]{
		Repository:       repo,
		UserFactory:      newUser,
		AggregateFactory: newCounter,
		Events: []cqrs.EventRegistration[counter]{
			{Type: evtCounterCreated, Sample: &counterCreated{}},
			{Type: evtCounterRenamed, Sample: &counterRenamed{}},
		},
		ReadModel: &cqrs.ReadModelConfig{Created: evtCounterCreated, PollEvery: time.Millisecond},
	}
}

func handleCreateCounter(t *testing.T, stack *cqrs.Stack[counter]) uuid.UUID {
	t.Helper()

	id := uuid.New()
	_, err := stack.CommandHandler.HandleCommand(context.Background(), createCounter{
		CommandBase: eventsourcing.NewCommandBase[counter](id, newUser()),
	})
	require.NoError(t, err)

	return id
}

func TestNew(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stack, err := cqrs.New(ctx, counterConfig(eventrepository.NewInMemoryEventRepository()))
	require.NoError(t, err)

	assert.Equal(t, counterType, stack.AggregateType)
	assert.NotNil(t, stack.Repository)
	assert.NotNil(t, stack.UserFactory)
	assert.NotNil(t, stack.Factory)
	assert.NotNil(t, stack.Registry)
	assert.NotNil(t, stack.Store)
	assert.NotNil(t, stack.CommandHandler)
	assert.NotNil(t, stack.Projector)
	assert.NotNil(t, stack.ReadModel)

	eventType, err := stack.Registry.EventTypeOf(&counterRenamed{})
	require.NoError(t, err)
	assert.Equal(t, evtCounterRenamed, eventType)
}

func TestNewDefaultUserFactory(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	cfg := counterConfig(repo)
	cfg.UserFactory = nil

	stack, err := cqrs.New(context.Background(), cfg)
	require.NoError(t, err)
	require.NotNil(t, stack.UserFactory)

	issuer := eventsourcing.NewUUIDUser(uuid.New())
	id := uuid.New()
	_, err = stack.CommandHandler.HandleCommand(context.Background(), createCounter{
		CommandBase: eventsourcing.NewCommandBase[counter](id, issuer),
	})
	require.NoError(t, err)

	events, err := stack.Store.Load(context.Background(), counterType, id)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, issuer.Id(), events[0].IssuedBy().Id())
}

func TestNewDefaultUserFactoryRejectsNonUUIDIssuer(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	cfg := counterConfig(repo)
	cfg.UserFactory = nil
	cfg.ReadModel = nil

	stack, err := cqrs.New(context.Background(), cfg)
	require.NoError(t, err)

	id := uuid.New()
	eventId := uuid.New()
	require.NoError(t, repo.Save(context.Background(), eventsourcing.EventInternal{
		EventId:          eventId,
		EventType:        evtCounterCreated,
		EventIssuedBy:    "alice",
		EventIssuedAt:    time.Now(),
		AggregateType:    counterType,
		AggregateId:      id,
		AggregateVersion: 1,
		EventData:        []byte("{}"),
	}))

	_, err = stack.Store.Load(context.Background(), counterType, id)

	require.Error(t, err)
	assert.ErrorContains(t, err, eventId.String())
}

func TestNewWithoutReadModel(t *testing.T) {
	cfg := counterConfig(eventrepository.NewInMemoryEventRepository())
	cfg.ReadModel = nil
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stack, err := cqrs.New(ctx, cfg)
	require.NoError(t, err)

	assert.Nil(t, stack.ReadModel)
	assert.Nil(t, stack.Projector)
}

func eventuallyHolds(t *testing.T, stack *cqrs.Stack[counter], ids ...uuid.UUID) {
	t.Helper()

	assert.Eventually(t, func() bool {
		found, err := stack.ReadModel.Find(context.Background(), nil)
		if err != nil || len(found) != len(ids) {
			return false
		}
		for _, aggregate := range found {
			if !slices.Contains(ids, aggregate.AggregateId()) {
				return false
			}
		}

		return true
	}, 5*time.Second, 10*time.Millisecond)
}

func TestNewProjectorFeedsReadModel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stack, err := cqrs.New(ctx, counterConfig(eventrepository.NewInMemoryEventRepository()))
	require.NoError(t, err)

	id := handleCreateCounter(t, stack)

	eventuallyHolds(t, stack, id)
}

// A restarted application starts with an empty read model, and the deliveries of the past are gone.
func TestNewFillsReadModelFromStoredEvents(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	first, stop := context.WithCancel(context.Background())
	stack, err := cqrs.New(first, counterConfig(repo))
	require.NoError(t, err)
	before := handleCreateCounter(t, stack)
	eventuallyHolds(t, stack, before)
	stop()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restarted, err := cqrs.New(ctx, counterConfig(repo))
	require.NoError(t, err)

	eventuallyHolds(t, restarted, before)
	after := handleCreateCounter(t, restarted)
	eventuallyHolds(t, restarted, before, after)
}

func TestNewReadModelReceivesItsAggregateTypeOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := eventrepository.NewInMemoryEventRepository()
	counters, err := cqrs.New(ctx, counterConfig(repo))
	require.NoError(t, err)
	gadgets, err := cqrs.New(ctx, cqrs.Config[gadget]{
		Repository:       repo,
		UserFactory:      newUser,
		AggregateFactory: newGadget,
		Events:           []cqrs.EventRegistration[gadget]{{Type: evtGadgetCreated, Sample: &gadgetCreated{}}},
	})
	require.NoError(t, err)

	_, err = gadgets.CommandHandler.HandleCommand(ctx, createGadget{
		CommandBase: eventsourcing.NewCommandBase[gadget](uuid.New(), newUser()),
	})
	require.NoError(t, err)
	id := handleCreateCounter(t, counters)

	eventuallyHolds(t, counters, id)
}

func TestNewFailsWhenStoredEventsCannotBeRead(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	require.NoError(t, repo.Save(context.Background(), eventsourcing.EventInternal{
		EventId:       uuid.New(),
		EventType:     "counter.unknown",
		EventIssuedBy: uuid.NewString(),
		AggregateType: counterType,
		AggregateId:   uuid.New(),
		EventData:     []byte("{}"),
	}))

	stack, err := cqrs.New(context.Background(), counterConfig(repo))

	require.Error(t, err)
	assert.Nil(t, stack)
}

func TestNewInvalidConfig(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*cqrs.Config[counter])
		wantField string
	}{
		{"no repository", func(c *cqrs.Config[counter]) { c.Repository = nil }, "Repository"},
		{"no aggregate factory", func(c *cqrs.Config[counter]) { c.AggregateFactory = nil }, "AggregateFactory"},
		{"read model without created event", func(c *cqrs.Config[counter]) { c.ReadModel.Created = "" }, "ReadModel.Created"},
		{"negative poll", func(c *cqrs.Config[counter]) { c.ReadModel.PollEvery = -1 }, "ReadModel.PollEvery"},
		{"nil aggregate", func(c *cqrs.Config[counter]) { c.AggregateFactory = func() *counter { return nil } }, "AggregateFactory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := counterConfig(eventrepository.NewInMemoryEventRepository())
			tt.mutate(&cfg)

			stack, err := cqrs.New(context.Background(), cfg)

			require.ErrorIs(t, err, eventsourcing.ErrInvalidConfig)
			assert.ErrorContains(t, err, tt.wantField)
			assert.Nil(t, stack)
		})
	}
}

func TestNewInvalidEvents(t *testing.T) {
	tests := []struct {
		name    string
		events  []cqrs.EventRegistration[counter]
		wantErr error
	}{
		{
			name: "duplicate event type",
			events: []cqrs.EventRegistration[counter]{
				{Type: evtCounterCreated, Sample: &counterCreated{}},
				{Type: evtCounterCreated, Sample: &counterRenamed{}},
			},
			wantErr: eventsourcing.ErrEventAlreadyRegistered,
		},
		{
			name: "duplicate sample type",
			events: []cqrs.EventRegistration[counter]{
				{Type: evtCounterCreated, Sample: &counterCreated{}},
				{Type: evtCounterRenamed, Sample: &counterCreated{}},
			},
			wantErr: eventsourcing.ErrEventAlreadyRegistered,
		},
		{
			name:    "nil sample",
			events:  []cqrs.EventRegistration[counter]{{Type: evtCounterCreated}},
			wantErr: eventsourcing.ErrInvalidConfig,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := counterConfig(eventrepository.NewInMemoryEventRepository())
			cfg.Events = tt.events

			stack, err := cqrs.New(context.Background(), cfg)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, stack)
		})
	}
}
