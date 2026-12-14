package main

import (
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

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
