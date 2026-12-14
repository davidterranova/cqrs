package main

import (
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

const (
	EvtTypeGroupCreated eventsourcing.EventType = "group.created"
	EvtTypeGroupNameSet eventsourcing.EventType = "group.name-set"
)

// RegisterEvents registers events so they can be hydrated from the event store
func RegisterEvents(registry eventsourcing.EventRegistry[Group]) {
	registry.Register(EvtTypeGroupCreated, func() eventsourcing.Event[Group] {
		return &EvtGroupCreated{
			EventBase: &eventsourcing.EventBase[Group]{},
		}
	})
	registry.Register(EvtTypeGroupNameSet, func() eventsourcing.Event[Group] {
		return &EvtGroupNameSet{
			EventBase: &eventsourcing.EventBase[Group]{},
		}
	})
}

// EvtGroupCreated is emitted when a group is created
type EvtGroupCreated struct {
	*eventsourcing.EventBase[Group]
}

// NewEvtGroupCreated is a helper to create a new EvtGroupCreated event
// with the appropriate event base
func NewEvtGroupCreated(aggregateId uuid.UUID, createdBy eventsourcing.User) *EvtGroupCreated {
	return &EvtGroupCreated{
		EventBase: eventsourcing.NewEventBase[Group](
			GroupAggregateType,
			EvtTypeGroupCreated,
			aggregateId,
			createdBy,
		),
	}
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
	*eventsourcing.EventBase[Group]
	// Name is the new name of the group
	//! Make sure to have all the properties of the event exported
	//! or they will not be marshalled / unmarshalled properly
	Name string
}

func NewEvtGroupNameSet(aggregateId uuid.UUID, updatedBy eventsourcing.User, name string) *EvtGroupNameSet {
	return &EvtGroupNameSet{
		EventBase: eventsourcing.NewEventBase[Group](
			GroupAggregateType,
			EvtTypeGroupNameSet,
			aggregateId,
			updatedBy,
		),
		Name: name,
	}
}

func (e EvtGroupNameSet) Apply(g *Group) error {
	// helper to define the aggregate base properties (modified_at, ..)
	g.Process(e)
	// update the aggregate name
	g.name = e.Name

	return nil
}
