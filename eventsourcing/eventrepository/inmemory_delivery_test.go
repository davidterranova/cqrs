//go:build unit

package eventrepository_test

import (
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
)

func TestInMemoryEventRepositoryDelivery(t *testing.T) {
	testDelivery(t, eventrepository.NewInMemoryEventRepository())
}

func TestInMemoryEventRepositoryReadModel(t *testing.T) {
	testReadModel(t, eventrepository.NewInMemoryEventRepository())
}
