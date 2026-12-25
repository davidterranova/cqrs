//go:build unit

package eventrepository_test

import (
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
)

func TestInMemoryEventRepositoryVersionConflict(t *testing.T) {
	testVersionConflict(t, eventrepository.NewInMemoryEventRepository())
}
