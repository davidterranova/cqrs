//go:build unit

package cqrs_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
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
		Outbox:             true,
		PublisherBatchSize: 10,
		PublisherBackoff:   true,
		ReadModel:          &cqrs.ReadModelConfig{Created: evtCounterCreated},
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

func unpublished(t *testing.T, repo eventsourcing.EventRepository, aggregateType eventsourcing.AggregateType) int {
	t.Helper()

	events, err := repo.GetUnpublished(context.Background(), aggregateType, 100)
	require.NoError(t, err)

	return len(events)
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
	assert.NotNil(t, stack.Stream, "an in-memory stream is created when none is given")
	assert.NotNil(t, stack.Publisher)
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
		CommandBase: eventsourcing.NewCommandBase[counter](id, counterType, issuer),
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

	stack, err := cqrs.New(context.Background(), cfg)
	require.NoError(t, err)

	id := uuid.New()
	eventId := uuid.New()
	require.NoError(t, repo.Save(context.Background(), false, eventsourcing.EventInternal{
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
}

func TestNewPublisherFeedsReadModel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stack, err := cqrs.New(ctx, counterConfig(eventrepository.NewInMemoryEventRepository()))
	require.NoError(t, err)

	id := handleCreateCounter(t, stack)

	assert.Eventually(t, func() bool {
		found, err := stack.ReadModel.Find(ctx, nil)

		return err == nil && len(found) == 1 && found[0].AggregateId() == id
	}, 5*time.Second, 10*time.Millisecond)
}

func TestNewManualPublisher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := eventrepository.NewInMemoryEventRepository()
	cfg := counterConfig(repo)
	cfg.ManualPublisher = true
	stack, err := cqrs.New(ctx, cfg)
	require.NoError(t, err)
	assert.False(t, stack.Publisher.Running())

	handleCreateCounter(t, stack)
	assert.Equal(t, 1, unpublished(t, repo, counterType))

	go stack.Publisher.Run(ctx)

	assert.Eventually(t, func() bool { return unpublished(t, repo, counterType) == 0 }, 5*time.Second, 10*time.Millisecond)
}

func TestNewWithoutOutbox(t *testing.T) {
	tests := []struct {
		name   string
		manual bool
	}{
		{"publisher not started", false},
		{"opt-out without outbox", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := counterConfig(eventrepository.NewInMemoryEventRepository())
			cfg.Outbox = false
			cfg.ReadModel = nil
			cfg.ManualPublisher = tt.manual

			stack, err := cqrs.New(context.Background(), cfg)

			require.NoError(t, err)
			assert.False(t, stack.Publisher.Running())
		})
	}
}

func TestNewPublisherStartsOnlyWhenNew(t *testing.T) {
	t.Run("publisher runs after New", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		stack, err := cqrs.New(ctx, counterConfig(eventrepository.NewInMemoryEventRepository()))
		require.NoError(t, err)
		assert.True(t, stack.Publisher.Running())

		cancel()
		assert.Eventually(t, func() bool { return !stack.Publisher.Running() }, 5*time.Second, 10*time.Millisecond)
	})

	t.Run("done context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		stack, err := cqrs.New(ctx, counterConfig(eventrepository.NewInMemoryEventRepository()))
		require.NoError(t, err)

		assert.Eventually(t, func() bool { return !stack.Publisher.Running() }, 5*time.Second, 10*time.Millisecond)
	})

	t.Run("failed New", func(t *testing.T) {
		repo := &countingRepository{EventRepository: eventrepository.NewInMemoryEventRepository()}
		cfg := counterConfig(repo)
		cfg.Events = []cqrs.EventRegistration[counter]{
			{Type: evtCounterCreated, Sample: &counterCreated{}},
			{Type: evtCounterCreated, Sample: &counterRenamed{}},
		}

		_, err := cqrs.New(context.Background(), cfg)

		require.ErrorIs(t, err, eventsourcing.ErrEventAlreadyRegistered)
		assert.Zero(t, repo.polls.Load(), "no publisher polls the repository")
	})
}

func TestNewPublisherRepositoryFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := &countingRepository{EventRepository: eventrepository.NewInMemoryEventRepository(), err: errors.New("db down")}
	cfg := counterConfig(repo)
	cfg.PublisherBackoff = false

	stack, err := cqrs.New(ctx, cfg)

	require.NoError(t, err)
	assert.NotNil(t, stack)
	assert.Eventually(t, func() bool { return repo.polls.Load() > 1 }, 5*time.Second, 10*time.Millisecond, "the publisher retries")
}

func TestNewRunOnRunningPublisher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	buf := &syncBuffer{}
	previous := log.Logger
	log.Logger = zerolog.New(buf)
	defer func() { log.Logger = previous }()

	stream := &recordingStream{}
	cfg := counterConfig(eventrepository.NewInMemoryEventRepository())
	cfg.ReadModel = nil
	cfg.EventStream = stream
	stack, err := cqrs.New(ctx, cfg)
	require.NoError(t, err)

	returned := make(chan struct{})
	go func() {
		stack.Publisher.Run(ctx)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return on a running publisher")
	}
	assert.Contains(t, buf.String(), "already running")
	assert.True(t, stack.Publisher.Running(), "the first loop is unaffected")

	_, err = stack.CommandHandler.HandleCommand(ctx, createCounterWithTwoEvents{
		CommandBase: eventsourcing.NewCommandBase[counter](uuid.New(), counterType, newUser()),
	})
	require.NoError(t, err)

	assert.Eventually(t, func() bool { return unpublished(t, cfg.Repository, counterType) == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, 2, stream.count(), "each event is published once")
}

// countingRepository counts the polls of the publisher and can make them fail.
type countingRepository struct {
	eventsourcing.EventRepository
	polls atomic.Int64
	err   error
}

func (r *countingRepository) GetUnpublished(ctx context.Context, t eventsourcing.AggregateType, n int) ([]eventsourcing.EventInternal, error) {
	r.polls.Add(1)
	if r.err != nil {
		return nil, r.err
	}

	return r.EventRepository.GetUnpublished(ctx, t, n)
}

// recordingStream counts the published events.
type recordingStream struct {
	mu     sync.Mutex
	events int
}

func (s *recordingStream) Publish(events ...eventsourcing.Event[counter]) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events += len(events)

	return nil
}

func (s *recordingStream) Subscribe(eventsourcing.SubscribeFn[counter]) {}

func (s *recordingStream) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.events
}

type createCounterWithTwoEvents struct {
	eventsourcing.CommandBase[counter]
}

func (createCounterWithTwoEvents) Apply(*counter) ([]eventsourcing.Event[counter], error) {
	return []eventsourcing.Event[counter]{&counterCreated{}, &counterRenamed{}}, nil
}

// syncBuffer is a log sink safe for the publisher goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestNewPublisherReadsItsAggregateTypeOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := eventrepository.NewInMemoryEventRepository()
	counters, err := cqrs.New(ctx, counterConfig(repo))
	require.NoError(t, err)
	gadgets, err := cqrs.New(ctx, cqrs.Config[gadget]{
		Repository:         repo,
		UserFactory:        newUser,
		AggregateFactory:   newGadget,
		Events:             []cqrs.EventRegistration[gadget]{{Type: evtGadgetCreated, Sample: &gadgetCreated{}}},
		Outbox:             true,
		PublisherBatchSize: 10,
		ManualPublisher:    true,
	})
	require.NoError(t, err)

	handleCreateCounter(t, counters)
	_, err = gadgets.CommandHandler.HandleCommand(ctx, createGadget{
		CommandBase: eventsourcing.NewCommandBase[gadget](uuid.New(), newUser()),
	})
	require.NoError(t, err)

	assert.Eventually(t, func() bool { return unpublished(t, repo, counterType) == 0 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, 1, unpublished(t, repo, gadgetType))
}

func TestNewInvalidConfig(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*cqrs.Config[counter])
		wantField string
	}{
		{"no repository", func(c *cqrs.Config[counter]) { c.Repository = nil }, "Repository"},
		{"no aggregate factory", func(c *cqrs.Config[counter]) { c.AggregateFactory = nil }, "AggregateFactory"},
		{"read model without outbox", func(c *cqrs.Config[counter]) { c.Outbox = false }, "ReadModel"},
		{"read model without created event", func(c *cqrs.Config[counter]) { c.ReadModel.Created = "" }, "ReadModel.Created"},
		{"no batch size with outbox", func(c *cqrs.Config[counter]) { c.PublisherBatchSize = 0 }, "PublisherBatchSize"},
		{"negative stream buffer", func(c *cqrs.Config[counter]) { c.EventStreamBuffer = -1 }, "EventStreamBuffer"},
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
