//go:build unit

package eventsourcing_test

import (
	"context"
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type account struct {
	*eventsourcing.AggregateBase[account]
}

func newAccount() *account {
	return &account{AggregateBase: eventsourcing.NewAggregateBase[account](uuid.Nil, 0)}
}

func (account) AggregateType() eventsourcing.AggregateType { return "account" }

type accountOpened struct {
	eventsourcing.EventBase[account]
	EmailHash string
}

func (e accountOpened) Apply(a *account) error {
	a.Init(e)

	return nil
}

func (e accountOpened) UniqueClaims() []eventsourcing.UniqueValue {
	return []eventsourcing.UniqueValue{{Scope: "account.email", Value: e.EmailHash}}
}

type openAccount struct {
	eventsourcing.CommandBase[account]
	emailHash string
}

func (c openAccount) Apply(*account) ([]eventsourcing.Event[account], error) {
	return []eventsourcing.Event[account]{&accountOpened{EmailHash: c.emailHash}}, nil
}

func TestCommandClaimingAUniqueValue(t *testing.T) {
	registry := eventsourcing.NewEventRegistry[account]()
	require.NoError(t, registry.Register("account.opened", &accountOpened{}))
	store := eventsourcing.NewEventStore[account](eventrepository.NewInMemoryEventRepository(), registry, newTestUser)
	handler := eventsourcing.NewCommandHandler[account](store, registry, newAccount, eventsourcing.CacheOption{})
	open := func(emailHash string) error {
		_, err := handler.HandleCommand(context.Background(), openAccount{
			CommandBase: eventsourcing.NewCommandBase[account](uuid.New(), newTestUser()),
			emailHash:   emailHash,
		})

		return err
	}
	require.NoError(t, open("hash"))

	assert.ErrorIs(t, open("hash"), eventsourcing.ErrUniqueValueTaken)
	assert.ErrorIs(t, open(""), eventsourcing.ErrInvalidUniqueValue)
}
