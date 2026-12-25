//go:build unit

package eventrepository_test

import (
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
)

func TestInMemoryEventRepositoryUniqueValues(t *testing.T) {
	testUniqueValues(t, eventrepository.NewInMemoryEventRepository())
}
