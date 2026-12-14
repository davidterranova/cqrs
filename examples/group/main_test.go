//go:build unit

package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	group, err := run(ctx, "my group")
	require.NoError(t, err)

	assert.Equal(t, "my group", group.Name())
	assert.NotEqual(t, uuid.Nil, group.AggregateId())
}

func TestRunInvalidName(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := run(ctx, "")
	require.Error(t, err)
}
