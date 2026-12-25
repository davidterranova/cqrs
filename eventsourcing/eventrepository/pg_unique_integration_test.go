//go:build integration

package eventrepository_test

import (
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing/eventrepository"
	"github.com/stretchr/testify/require"
)

func TestPGEventRepositoryUniqueValues(t *testing.T) {
	repo, err := eventrepository.NewPGEventRepository(testDB(t), "")
	require.NoError(t, err)

	testUniqueValues(t, repo)
}
