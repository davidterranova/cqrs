package eventsourcing

import (
	"fmt"

	"github.com/google/uuid"
)

type UserFactory func() User

type User interface {
	Id() uuid.UUID
	String() string
	FromString(string) error
}

// UUIDUser is a User identified by a UUID. It is stored as the canonical text of the UUID.
type UUIDUser struct {
	id uuid.UUID
}

var _ User = (*UUIDUser)(nil)

// NewUUIDUser returns the user identified by id.
func NewUUIDUser(id uuid.UUID) *UUIDUser {
	return &UUIDUser{id: id}
}

// UUIDUserFactory is a UserFactory that returns a user with a new random UUID.
// It is the default user factory of cqrs.Config.
func UUIDUserFactory() User {
	return NewUUIDUser(uuid.New())
}

// Id returns the UUID of the user.
func (u *UUIDUser) Id() uuid.UUID {
	return u.id
}

// String returns the canonical text of the UUID (36 lowercase characters with hyphens).
func (u *UUIDUser) String() string {
	return u.id.String()
}

// FromString sets the id from the text of a UUID, in any form github.com/google/uuid accepts.
// On error the user is left unchanged.
func (u *UUIDUser) FromString(s string) error {
	id, err := uuid.Parse(s)
	if err != nil {
		return fmt.Errorf("invalid user id %q: %w", s, err)
	}
	u.id = id

	return nil
}
