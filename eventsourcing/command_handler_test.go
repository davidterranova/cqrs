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
	*eventsourcing.EventBase[testAgg]
}

func (e testEvtCreatedEvent) Apply(a *testAgg) error {
	a.Init(e)

	return nil
}

type testEvtValueSetEvent struct {
	*eventsourcing.EventBase[testAgg]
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

// testCmd emits n events: the first one is a creation event if create is set,
// the others set a value. Every event gets the version the command sets on it.
type testCmd struct {
	eventsourcing.CommandBase[testAgg]
	n       int
	create  bool
	version int
	// failAt is the 1-based index of the event whose Apply fails, 0 for none
	failAt int
}

func (c testCmd) Apply(*testAgg) ([]eventsourcing.Event[testAgg], error) {
	events := make([]eventsourcing.Event[testAgg], 0, c.n)
	for i := 1; i <= c.n; i++ {
		evtType := testEvtValueSet
		if c.create && i == 1 {
			evtType = testEvtCreated
		}
		base := eventsourcing.NewEventBaseFromRepository[testAgg](
			uuid.New(), evtType, c.IssuedBy(), time.Now().UTC(), testAggType, c.AggregateId(), c.version,
		)
		if evtType == testEvtCreated {
			events = append(events, &testEvtCreatedEvent{EventBase: base})

			continue
		}
		events = append(events, &testEvtValueSetEvent{EventBase: base, Value: i, Fail: i == c.failAt})
	}

	return events, nil
}

type testEnv struct {
	store   eventsourcing.EventStore[testAgg]
	handler eventsourcing.CommandHandler[testAgg]
	issuer  eventsourcing.User
}

func newTestEnv() testEnv {
	registry := eventsourcing.NewEventRegistry[testAgg]()
	registry.Register(testEvtCreated, func() eventsourcing.Event[testAgg] {
		return &testEvtCreatedEvent{EventBase: &eventsourcing.EventBase[testAgg]{}}
	})
	registry.Register(testEvtValueSet, func() eventsourcing.Event[testAgg] {
		return &testEvtValueSetEvent{EventBase: &eventsourcing.EventBase[testAgg]{}}
	})
	store := eventsourcing.NewEventStore[testAgg](eventrepository.NewInMemoryEventRepository(), registry, newTestUser, false)

	return testEnv{
		store: store,
		handler: eventsourcing.NewCommandHandler[testAgg](
			store, newTestAgg, eventsourcing.CacheOption{Disabled: true},
		),
		issuer: newTestUser(),
	}
}

func (e testEnv) handle(t *testing.T, id uuid.UUID, c testCmd) (*testAgg, error) {
	t.Helper()
	c.CommandBase = eventsourcing.NewCommandBase[testAgg](id, testAggType, e.issuer)

	return e.handler.HandleCommand(context.Background(), c)
}

func (e testEnv) versions(t *testing.T, id uuid.UUID) []int {
	t.Helper()
	events, err := e.store.Load(context.Background(), testAggType, id)
	require.NoError(t, err)

	versions := make([]int, 0, len(events))
	for _, evt := range events {
		versions = append(versions, evt.AggregateVersion())
	}

	return versions
}

func TestCommandHandlerHandleCommandVersions(t *testing.T) {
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
		{name: "version set by the command is replaced", cmd: testCmd{n: 1, create: true, version: 42}, wantVersions: []int{0}, wantVersion: 0},
		{name: "versions set by the command are replaced on an existing aggregate", seed: 2, cmd: testCmd{n: 2, version: 42}, wantVersions: []int{0, 1, 2, 3}, wantVersion: 3},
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

func TestCommandHandlerHandleCommandApplyFails(t *testing.T) {
	env := newTestEnv()
	id := uuid.New()

	_, err := env.handle(t, id, testCmd{n: 3, create: true, failAt: 2})
	require.Error(t, err)

	assert.Empty(t, env.versions(t, id), "no event is stored when one fails to apply")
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
		CommandBase: eventsourcing.NewCommandBase[testAgg](id, testAggType, env.issuer),
		n:           2,
		version:     42,
	}
	events, err := internal.ApplyCommand(context.Background(), agg, cmd)
	require.NoError(t, err)

	require.Len(t, events, 2)
	assert.Equal(t, 4, events[0].AggregateVersion())
	assert.Equal(t, 5, events[1].AggregateVersion())
}

func TestCommandHandlerHydrateAggregateStoredEvents(t *testing.T) {
	// rows as written by the release before the handler numbered events
	repo := eventrepository.NewInMemoryEventRepository()
	registry := eventsourcing.NewEventRegistry[testAgg]()
	registry.Register(testEvtCreated, func() eventsourcing.Event[testAgg] {
		return &testEvtCreatedEvent{EventBase: &eventsourcing.EventBase[testAgg]{}}
	})
	registry.Register(testEvtValueSet, func() eventsourcing.Event[testAgg] {
		return &testEvtValueSetEvent{EventBase: &eventsourcing.EventBase[testAgg]{}}
	})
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
	handler := eventsourcing.NewCommandHandler[testAgg](store, newTestAgg, eventsourcing.CacheOption{Disabled: true})

	agg, err := handler.HydrateAggregate(context.Background(), testAggType, id)
	require.NoError(t, err)

	assert.Equal(t, id, agg.AggregateId())
	assert.Equal(t, 1, agg.AggregateVersion())
	assert.Equal(t, 7, agg.value)
}
