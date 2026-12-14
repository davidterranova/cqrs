package main

import (
	"context"

	"github.com/davidterranova/cqrs/eventsourcing"
)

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
