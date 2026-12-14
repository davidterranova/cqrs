//go:build unit

package eventsourcing_test

import (
	"testing"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUUIDUser_Id(t *testing.T) {
	id := uuid.New()

	assert.Equal(t, id, eventsourcing.NewUUIDUser(id).Id())
}

func TestUUIDUser_String(t *testing.T) {
	tests := []struct {
		name string
		id   uuid.UUID
		want string
	}{
		{"canonical lowercase", uuid.MustParse("6F9619FF-8B86-D011-B42D-00C04FC964FF"), "6f9619ff-8b86-d011-b42d-00c04fc964ff"},
		{"nil uuid", uuid.Nil, "00000000-0000-0000-0000-000000000000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, eventsourcing.NewUUIDUser(tt.id).String())
		})
	}
}

func TestUUIDUser_FromString(t *testing.T) {
	const canonical = "6f9619ff-8b86-d011-b42d-00c04fc964ff"
	want := uuid.MustParse(canonical)

	tests := []struct {
		name string
		in   string
	}{
		{"canonical", canonical},
		{"uppercase", "6F9619FF-8B86-D011-B42D-00C04FC964FF"},
		{"braces", "{" + canonical + "}"},
		{"urn", "urn:uuid:" + canonical},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := eventsourcing.UUIDUserFactory()

			require.NoError(t, u.FromString(tt.in))
			assert.Equal(t, want, u.Id())
			assert.Equal(t, canonical, u.String())
		})
	}
}

func TestUUIDUser_FromStringInvalid(t *testing.T) {
	for _, in := range []string{"", "not-a-uuid", "alice"} {
		t.Run(in, func(t *testing.T) {
			id := uuid.New()
			u := eventsourcing.NewUUIDUser(id)

			require.Error(t, u.FromString(in))
			assert.Equal(t, id, u.Id(), "the user is left unchanged")
		})
	}
}

func TestUUIDUserFactory(t *testing.T) {
	a, b := eventsourcing.UUIDUserFactory(), eventsourcing.UUIDUserFactory()

	assert.IsType(t, &eventsourcing.UUIDUser{}, a)
	assert.NotEqual(t, a.Id(), b.Id())
}
