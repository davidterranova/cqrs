//go:build unit

package eventsourcing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAggType      eventsourcing.AggregateType = "test"
	testEvtCreated   eventsourcing.EventType     = "test.created"
	testEvtValueSet  eventsourcing.EventType     = "test.value-set"
	errMsgApplyFails                             = "apply fails"
)

type testAgg struct {
	*eventsourcing.AggregateBase[testAgg]
	value int
}

func newTestAgg() *testAgg {
	return &testAgg{AggregateBase: eventsourcing.NewAggregateBase[testAgg](uuid.Nil, 0)}
}

func (testAgg) AggregateType() eventsourcing.AggregateType { return testAggType }

type testUser struct{ id uuid.UUID }

func newTestUser() eventsourcing.User { return &testUser{id: uuid.New()} }

func (u *testUser) Id() uuid.UUID  { return u.id }
func (u *testUser) String() string { return u.id.String() }
func (u *testUser) FromString(s string) (err error) {
	u.id, err = uuid.Parse(s)

	return err
}

type testEvtCreatedEvent struct {
	eventsourcing.EventBase[testAgg]
}

func (e testEvtCreatedEvent) Apply(a *testAgg) error {
	a.Init(e)

	return nil
}

type testEvtValueSetEvent struct {
	eventsourcing.EventBase[testAgg]
	Value int
	Fail  bool `json:"-"`
}

func (e testEvtValueSetEvent) Apply(a *testAgg) error {
	if e.Fail {
		return errors.New(errMsgApplyFails)
	}
	a.Process(e)
	a.value = e.Value

	return nil
}

// testEvtUnregisteredEvent is never registered
type testEvtUnregisteredEvent struct {
	eventsourcing.EventBase[testAgg]
}

func (e testEvtUnregisteredEvent) Apply(a *testAgg) error {
	a.Process(e)

	return nil
}

// testEvtNilBaseEvent embeds a pointer that is left nil
type testEvtNilBaseEvent struct {
	*eventsourcing.EventBase[testAgg]
}

func (e testEvtNilBaseEvent) Apply(*testAgg) error { return nil }

// testCmd emits n events: the first one is a creation event if create is set,
// the others set a value. The events are built from their payload only,
// unless preset is given: every event then starts with that base.
type testCmd struct {
	eventsourcing.CommandBase[testAgg]
	n      int
	create bool
	preset *eventsourcing.EventBase[testAgg]
	// extra is emitted after the n events
	extra eventsourcing.Event[testAgg]
	// failAt is the 1-based index of the event whose Apply fails, 0 for none
	failAt int
}

func (c testCmd) base() eventsourcing.EventBase[testAgg] {
	if c.preset == nil {
		return eventsourcing.EventBase[testAgg]{}
	}

	return *c.preset
}

func (c testCmd) Apply(*testAgg) ([]eventsourcing.Event[testAgg], error) {
	events := make([]eventsourcing.Event[testAgg], 0, c.n+1)
	for i := 1; i <= c.n; i++ {
		if c.create && i == 1 {
			events = append(events, &testEvtCreatedEvent{EventBase: c.base()})

			continue
		}
		events = append(events, &testEvtValueSetEvent{EventBase: c.base(), Value: i, Fail: i == c.failAt})
	}
	if c.extra != nil {
		events = append(events, c.extra)
	}

	return events, nil
}

type testEnv struct {
	store   eventsourcing.EventStore[testAgg]
	handler eventsourcing.CommandHandler[testAgg]
	issuer  eventsourcing.User
}

func newTestRegistry() eventsourcing.EventRegistry[testAgg] {
	registry := eventsourcing.NewEventRegistry[testAgg]()
	must(registry.Register(testEvtCreated, &testEvtCreatedEvent{}))
	must(registry.Register(testEvtValueSet, &testEvtValueSetEvent{}))

	return registry
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func newTestEnvWith(registry eventsourcing.EventRegistry[testAgg], cache eventsourcing.CacheOption) testEnv {
	store := eventsourcing.NewEventStore[testAgg](eventrepository.NewInMemoryEventRepository(), registry, newTestUser, false)

	return testEnv{
		store:   store,
		handler: eventsourcing.NewCommandHandler[testAgg](store, registry, newTestAgg, cache),
		issuer:  newTestUser(),
	}
}

func newTestEnv() testEnv {
	return newTestEnvWith(newTestRegistry(), eventsourcing.CacheOption{Disabled: true})
}

func (e testEnv) handle(t *testing.T, id uuid.UUID, c testCmd) (*testAgg, error) {
	t.Helper()
	c.CommandBase = eventsourcing.NewCommandBase[testAgg](id, e.issuer)

	return e.handler.HandleCommand(context.Background(), c)
}

func (e testEnv) load(t *testing.T, id uuid.UUID) []eventsourcing.Event[testAgg] {
	t.Helper()
	events, err := e.store.Load(context.Background(), testAggType, id)
	require.NoError(t, err)

	return events
}

func (e testEnv) versions(t *testing.T, id uuid.UUID) []int {
	t.Helper()
	events := e.load(t, id)

	versions := make([]int, 0, len(events))
	for _, evt := range events {
		versions = append(versions, evt.AggregateVersion())
	}

	return versions
}

func TestCommandHandlerHandleCommandVersions(t *testing.T) {
	otherBase := eventsourcing.NewEventBaseFromRepository[testAgg](
		uuid.New(), "other.type", newTestUser(), time.Unix(0, 0), "other", uuid.New(), 42,
	)
	tests := []struct {
		name string
		// seed is the number of events stored before the command, the first one creates the aggregate
		seed         int
		cmd          testCmd
		wantVersions []int
		wantVersion  int
	}{
		{name: "new aggregate, three events", cmd: testCmd{n: 3, create: true}, wantVersions: []int{0, 1, 2}, wantVersion: 2},
		{name: "aggregate at version 3, two events", seed: 4, cmd: testCmd{n: 2}, wantVersions: []int{0, 1, 2, 3, 4, 5}, wantVersion: 5},
		{name: "aggregate at version 0, one event", seed: 1, cmd: testCmd{n: 1}, wantVersions: []int{0, 1}, wantVersion: 1},
		{name: "version set by the command is replaced", cmd: testCmd{n: 1, create: true, preset: otherBase}, wantVersions: []int{0}, wantVersion: 0},
		{name: "versions set by the command are replaced on an existing aggregate", seed: 2, cmd: testCmd{n: 2, preset: otherBase}, wantVersions: []int{0, 1, 2, 3}, wantVersion: 3},
		{name: "no events", seed: 2, cmd: testCmd{n: 0}, wantVersions: []int{0, 1}, wantVersion: 1},
		{name: "no events on a new aggregate", cmd: testCmd{n: 0}, wantVersions: []int{}, wantVersion: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv()
			id := uuid.New()
			if tt.seed > 0 {
				_, err := env.handle(t, id, testCmd{n: tt.seed, create: true})
				require.NoError(t, err)
			}

			agg, err := env.handle(t, id, tt.cmd)
			require.NoError(t, err)

			assert.Equal(t, tt.wantVersion, agg.AggregateVersion())
			assert.Equal(t, tt.wantVersions, env.versions(t, id))
		})
	}
}

func TestCommandHandlerHandleCommandEventBase(t *testing.T) {
	// a base the command sets itself: the handler's values replace it
	otherBase := eventsourcing.NewEventBaseFromRepository[testAgg](
		uuid.New(), "other.type", newTestUser(), time.Unix(0, 0), "other", uuid.New(), 42,
	)
	tests := []struct {
		name   string
		preset *eventsourcing.EventBase[testAgg]
	}{
		{name: "events built from their payload only"},
		{name: "values set by the command are overwritten", preset: otherBase},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv()
			id := uuid.New()
			start := time.Now().UTC()

			_, err := env.handle(t, id, testCmd{n: 3, create: true, preset: tt.preset})
			require.NoError(t, err)

			events := env.load(t, id)
			require.Len(t, events, 3)
			wantTypes := []eventsourcing.EventType{testEvtCreated, testEvtValueSet, testEvtValueSet}
			ids := map[uuid.UUID]struct{}{}
			for i, evt := range events {
				assert.Equal(t, wantTypes[i], evt.EventType())
				assert.Equal(t, id, evt.AggregateId())
				assert.Equal(t, env.issuer.String(), evt.IssuedBy().String())
				assert.Equal(t, testAggType, evt.AggregateType())
				assert.NotEqual(t, uuid.Nil, evt.Id())
				assert.Equal(t, time.UTC, evt.IssuedAt().Location())
				assert.False(t, evt.IssuedAt().Before(start))
				ids[evt.Id()] = struct{}{}
			}
			assert.Len(t, ids, 3, "event ids are distinct")
		})
	}
}

func TestCommandHandlerHandleCommandInvalidEvents(t *testing.T) {
	tests := []struct {
		name     string
		registry eventsourcing.EventRegistry[testAgg]
		cmd      testCmd
		wantErr  error
		wantMsg  []string
	}{
		{
			name: "unregistered event", registry: newTestRegistry(),
			cmd:     testCmd{n: 1, create: true, extra: &testEvtUnregisteredEvent{}},
			wantErr: eventsourcing.ErrUnknownEventType,
		},
		{
			name: "event returned by value", registry: newTestRegistry(),
			cmd:     testCmd{n: 1, create: true, extra: testEvtUnregisteredEvent{}},
			wantErr: eventsourcing.ErrUnknownEventType,
		},
		{
			// such an event cannot be registered, so it is unknown to the handler
			name: "nil event base", registry: newTestRegistry(),
			cmd:     testCmd{n: 1, create: true, extra: &testEvtNilBaseEvent{}},
			wantErr: eventsourcing.ErrUnknownEventType,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// the cache is on: a failed command leaves it unchanged
			env := newTestEnvWith(tt.registry, eventsourcing.CacheOption{})
			id := uuid.New()

			_, err := env.handle(t, id, tt.cmd)

			require.Error(t, err)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			for _, msg := range tt.wantMsg {
				assert.Contains(t, err.Error(), msg)
			}
			assert.Empty(t, env.load(t, id), "no event is stored")

			// the aggregate is still new
			agg, err := env.handle(t, id, testCmd{n: 1, create: true})
			require.NoError(t, err)
			assert.Equal(t, 0, agg.AggregateVersion())
		})
	}
}

func TestCommandHandlerHandleCommandApplyFails(t *testing.T) {
	env := newTestEnv()
	id := uuid.New()

	_, err := env.handle(t, id, testCmd{n: 3, create: true, failAt: 2})
	require.Error(t, err)

	assert.Empty(t, env.versions(t, id), "no event is stored when one fails to apply")
}

// testOtherTypeCmd reports an aggregate type other than the one of testAgg
type testOtherTypeCmd struct{ testCmd }

func (testOtherTypeCmd) AggregateType() eventsourcing.AggregateType { return "other" }

func TestCommandHandlerHandleCommandAggregateTypeFromT(t *testing.T) {
	tests := []struct {
		name string
		cmd  func(id uuid.UUID, issuer eventsourcing.User) eventsourcing.Command[testAgg]
	}{
		{
			name: "command base built without the constructor",
			cmd: func(id uuid.UUID, issuer eventsourcing.User) eventsourcing.Command[testAgg] {
				base := eventsourcing.CommandBase[testAgg]{BCAggregateId: id, BCIssuedBy: issuer}

				return testCmd{CommandBase: base, n: 1}
			},
		},
		{
			name: "custom command reporting another type",
			cmd: func(id uuid.UUID, issuer eventsourcing.User) eventsourcing.Command[testAgg] {
				return testOtherTypeCmd{testCmd{CommandBase: eventsourcing.NewCommandBase[testAgg](id, issuer), n: 1}}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv()
			id := uuid.New()
			_, err := env.handle(t, id, testCmd{n: 2, create: true})
			require.NoError(t, err)

			agg, err := env.handler.HandleCommand(context.Background(), tt.cmd(id, env.issuer))
			require.NoError(t, err)

			assert.Equal(t, 2, agg.AggregateVersion())
			events := env.load(t, id)
			require.Len(t, events, 3)
			for _, evt := range events {
				assert.Equal(t, testAggType, evt.AggregateType())
			}
		})
	}
}

func TestCommandHandlerHandleCommandNilAggregate(t *testing.T) {
	registry := newTestRegistry()
	store := eventsourcing.NewEventStore[testAgg](eventrepository.NewInMemoryEventRepository(), registry, newTestUser, false)
	handler := eventsourcing.NewCommandHandler[testAgg](
		store, registry, func() *testAgg { return nil }, eventsourcing.CacheOption{Disabled: true},
	)
	cmd := testCmd{CommandBase: eventsourcing.NewCommandBase[testAgg](uuid.New(), newTestUser()), n: 1, create: true}

	require.NotPanics(t, func() {
		_, err := handler.HandleCommand(context.Background(), cmd)
		require.ErrorIs(t, err, eventsourcing.ErrNilAggregate)
	})
}

func TestCommandHandlerApplyCommand(t *testing.T) {
	env := newTestEnv()
	id := uuid.New()
	_, err := env.handle(t, id, testCmd{n: 4, create: true})
	require.NoError(t, err)

	agg, err := env.handler.HydrateAggregate(context.Background(), testAggType, id)
	require.NoError(t, err)

	internal, ok := env.handler.(eventsourcing.InternalCommandHandler[testAgg])
	require.True(t, ok)
	cmd := testCmd{
		CommandBase: eventsourcing.NewCommandBase[testAgg](id, env.issuer),
		n:           2,
	}
	events, err := internal.ApplyCommand(context.Background(), agg, cmd)
	require.NoError(t, err)

	require.Len(t, events, 2)
	assert.Equal(t, 4, events[0].AggregateVersion())
	assert.Equal(t, 5, events[1].AggregateVersion())
}

func TestCommandHandlerHydrateAggregateStoredEvents(t *testing.T) {
	// rows as written by the release before the handler set the event base
	repo := eventrepository.NewInMemoryEventRepository()
	registry := newTestRegistry()
	issuer := newTestUser()
	id := uuid.New()
	now := time.Now().UTC()
	require.NoError(t, repo.Save(context.Background(), false,
		eventsourcing.EventInternal{
			EventId: uuid.New(), EventIssuedAt: now, EventIssuedBy: issuer.String(), EventType: testEvtCreated,
			EventData: []byte(`{}`), AggregateType: testAggType, AggregateId: id, AggregateVersion: 0,
		},
		eventsourcing.EventInternal{
			EventId: uuid.New(), EventIssuedAt: now, EventIssuedBy: issuer.String(), EventType: testEvtValueSet,
			EventData: []byte(`{"Value":7}`), AggregateType: testAggType, AggregateId: id, AggregateVersion: 1,
		},
	))
	store := eventsourcing.NewEventStore[testAgg](repo, registry, newTestUser, false)
	handler := eventsourcing.NewCommandHandler[testAgg](store, registry, newTestAgg, eventsourcing.CacheOption{Disabled: true})

	agg, err := handler.HydrateAggregate(context.Background(), testAggType, id)
	require.NoError(t, err)

	assert.Equal(t, id, agg.AggregateId())
	assert.Equal(t, 1, agg.AggregateVersion())
	assert.Equal(t, 7, agg.value)
}

func TestCommandHandlerHydrateAggregateUnknownStoredEvent(t *testing.T) {
	repo := eventrepository.NewInMemoryEventRepository()
	id := uuid.New()
	require.NoError(t, repo.Save(context.Background(), false,
		eventsourcing.EventInternal{
			EventId: uuid.New(), EventIssuedAt: time.Now().UTC(), EventIssuedBy: uuid.NewString(), EventType: "test.unknown",
			EventData: []byte(`{}`), AggregateType: testAggType, AggregateId: id,
		},
	))
	registry := newTestRegistry()
	store := eventsourcing.NewEventStore[testAgg](repo, registry, newTestUser, false)
	handler := eventsourcing.NewCommandHandler[testAgg](store, registry, newTestAgg, eventsourcing.CacheOption{Disabled: true})

	_, err := handler.HydrateAggregate(context.Background(), testAggType, id)

	require.ErrorIs(t, err, eventsourcing.ErrUnknownEventType)
}
