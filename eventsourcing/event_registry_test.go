//go:build unit

package eventsourcing_test

import (
	"testing"
	"time"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testEvtOther eventsourcing.EventType = "test.other"

// testEvtNoBase implements Event without embedding an EventBase
type testEvtNoBase struct{}

func (testEvtNoBase) Apply(*testAgg) error { return nil }
func (testEvtNoBase) Id() uuid.UUID        { return uuid.Nil }
func (testEvtNoBase) AggregateId() uuid.UUID {
	return uuid.Nil
}
func (testEvtNoBase) IssuedAt() time.Time                        { return time.Time{} }
func (testEvtNoBase) AggregateType() eventsourcing.AggregateType { return testAggType }
func (testEvtNoBase) IssuedBy() eventsourcing.User               { return nil }
func (testEvtNoBase) EventType() eventsourcing.EventType         { return "" }
func (testEvtNoBase) AggregateVersion() int                      { return 0 }

func TestEventRegistryRegister(t *testing.T) {
	tests := []struct {
		name    string
		sample  eventsourcing.Event[testAgg]
		evtType eventsourcing.EventType
		wantErr error
	}{
		{name: "new event type and Go type", sample: &testEvtUnregisteredEvent{}, evtType: testEvtOther},
		{name: "event type already registered", sample: &testEvtUnregisteredEvent{}, evtType: testEvtCreated, wantErr: eventsourcing.ErrEventAlreadyRegistered},
		{name: "Go type already registered", sample: &testEvtCreatedEvent{}, evtType: testEvtOther, wantErr: eventsourcing.ErrEventAlreadyRegistered},
		{name: "nil sample", sample: nil, evtType: testEvtOther, wantErr: eventsourcing.ErrInvalidConfig},
		{name: "sample by value", sample: testEvtUnregisteredEvent{}, evtType: testEvtOther, wantErr: eventsourcing.ErrInvalidConfig},
		{name: "pointer-embedded base", sample: &testEvtNilBaseEvent{}, evtType: testEvtOther, wantErr: eventsourcing.ErrInvalidConfig},
		{name: "no embedded base", sample: &testEvtNoBase{}, evtType: testEvtOther, wantErr: eventsourcing.ErrInvalidConfig},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := newTestRegistry()

			err := registry.Register(tt.evtType, tt.sample)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			// the first registrations stay
			got, err := registry.EventTypeOf(&testEvtCreatedEvent{})
			require.NoError(t, err)
			assert.Equal(t, testEvtCreated, got)
		})
	}
}

func TestEventRegistryRegisterDuplicateKeepsFirst(t *testing.T) {
	registry := newTestRegistry()
	require.ErrorIs(t, registry.Register(testEvtCreated, &testEvtUnregisteredEvent{}), eventsourcing.ErrEventAlreadyRegistered)

	base := eventsourcing.NewEventBaseFromRepository[testAgg](uuid.New(), testEvtCreated, newTestUser(), time.Now(), testAggType, uuid.New(), 0)
	event, err := registry.Hydrate(*base, []byte(`{}`))

	require.NoError(t, err)
	assert.IsType(t, &testEvtCreatedEvent{}, event)
}

func TestEventRegistryHydrate(t *testing.T) {
	registry := newTestRegistry()
	issuer := newTestUser()
	id := uuid.New()
	at := time.Now().UTC()
	base := eventsourcing.NewEventBaseFromRepository[testAgg](uuid.New(), testEvtValueSet, issuer, at, testAggType, id, 3)

	event, err := registry.Hydrate(*base, []byte(`{"Value":7}`))

	require.NoError(t, err)
	evt, ok := event.(*testEvtValueSetEvent)
	require.True(t, ok)
	assert.Equal(t, 7, evt.Value)
	assert.Equal(t, base.Id(), evt.Id())
	assert.Equal(t, testEvtValueSet, evt.EventType())
	assert.Equal(t, id, evt.AggregateId())
	assert.Equal(t, 3, evt.AggregateVersion())
	assert.Equal(t, at, evt.IssuedAt())
	assert.Equal(t, issuer.String(), evt.IssuedBy().String())
}

func TestEventRegistryHydrateUnknownType(t *testing.T) {
	base := eventsourcing.NewEventBaseFromRepository[testAgg](uuid.New(), "test.unknown", newTestUser(), time.Now(), testAggType, uuid.New(), 0)

	_, err := newTestRegistry().Hydrate(*base, []byte(`{}`))

	require.ErrorIs(t, err, eventsourcing.ErrUnknownEventType)
}

func TestEventRegistryEventTypeOf(t *testing.T) {
	tests := []struct {
		name    string
		event   eventsourcing.Event[testAgg]
		want    eventsourcing.EventType
		wantErr error
	}{
		{name: "registered", event: &testEvtValueSetEvent{Value: 1}, want: testEvtValueSet},
		{name: "unregistered", event: &testEvtUnregisteredEvent{}, wantErr: eventsourcing.ErrUnknownEventType},
		{name: "by value", event: testEvtValueSetEvent{}, wantErr: eventsourcing.ErrUnknownEventType},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newTestRegistry().EventTypeOf(tt.event)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
