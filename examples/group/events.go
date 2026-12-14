package main

import (
	"github.com/davidterranova/cqrs/eventsourcing"
)

const (
	EvtTypeGroupCreated eventsourcing.EventType = "group.created"
	EvtTypeGroupNameSet eventsourcing.EventType = "group.name-set"
)

// RegisterEvents registers events so they can be hydrated from the event store
// and so the command handler finds the event type of the events a command returns
func RegisterEvents(registry eventsourcing.EventRegistry[Group]) {
	registry.Register(EvtTypeGroupCreated, func() eventsourcing.Event[Group] {
		return &EvtGroupCreated{}
	})
	registry.Register(EvtTypeGroupNameSet, func() eventsourcing.Event[Group] {
		return &EvtGroupNameSet{}
	})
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
