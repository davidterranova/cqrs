package main

import (
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

// user is a minimal eventsourcing.User
type user struct {
	id uuid.UUID
}

func newUser() eventsourcing.User {
	return &user{id: uuid.New()}
}

func (u *user) Id() uuid.UUID {
	return u.id
}

// String is how the user is stored with the events
func (u *user) String() string {
	return u.id.String()
}

// FromString restores the user from what String returned
func (u *user) FromString(s string) error {
	id, err := uuid.Parse(s)
	if err != nil {
		return fmt.Errorf("invalid user id: %w", err)
	}
	u.id = id

	return nil
}
