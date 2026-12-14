package main

import (
	"context"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/readmodel"
	"github.com/google/uuid"
)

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

func NewInMemoryReadModel(eventStream eventsourcing.Subscriber[Group]) *inMemoryReadModel {
	return &inMemoryReadModel{
		rm: readmodel.NewInMemoryReadModel[Group](
			eventStream,
			NewGroup,
			EvtTypeGroupCreated,
			eventsourcing.EvtTypeNil, // Replace by the appropriate event type when the event is implemented
		),
	}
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
