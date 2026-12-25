package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

const (
	MemberAggregateType  eventsourcing.AggregateType = "member"
	EvtTypeMemberCreated eventsourcing.EventType     = "member.created"
)

// Member is the second aggregate of the service
type Member struct {
	*eventsourcing.AggregateBase[Member]

	name  string
	email string
}

func NewMember() *Member {
	return &Member{
		AggregateBase: eventsourcing.NewAggregateBase[Member](uuid.Nil, 0),
	}
}

func (m Member) AggregateType() eventsourcing.AggregateType {
	return MemberAggregateType
}

func (m Member) Name() string {
	return m.name
}

func (m Member) Email() string {
	return m.email
}

// EvtMemberCreated is emitted when a member is created
type EvtMemberCreated struct {
	eventsourcing.EventBase[Member]
	Name  string
	Email string
}

func (e EvtMemberCreated) Apply(m *Member) error {
	m.Init(e)
	m.name = e.Name
	m.email = e.Email

	return nil
}

// UniqueClaims makes the save fail when another member has the email.
func (e EvtMemberCreated) UniqueClaims() []eventsourcing.UniqueValue {
	// matched exactly, so normalised first; for real personal data, use a keyed hash
	hash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(e.Email))))

	return []eventsourcing.UniqueValue{{Scope: "member.email", Value: hex.EncodeToString(hash[:])}}
}

func memberEvents() []cqrs.EventRegistration[Member] {
	return []cqrs.EventRegistration[Member]{
		{Type: EvtTypeMemberCreated, Sample: &EvtMemberCreated{}},
	}
}

// cmdCreateMember is the command to create a member
type cmdCreateMember struct {
	eventsourcing.CommandBase[Member]
	Name  string
	Email string
}

func (c cmdCreateMember) Apply(aggregate *Member) ([]eventsourcing.Event[Member], error) {
	return []eventsourcing.Event[Member]{&EvtMemberCreated{Name: c.Name, Email: c.Email}}, nil
}

func createMember(ctx context.Context, handler eventsourcing.CommandHandler[Member], issuer eventsourcing.User, name, email string) (*Member, error) {
	if name == "" || email == "" {
		return nil, errors.New("create member: name and email are required")
	}

	return handler.HandleCommand(ctx, cmdCreateMember{
		CommandBase: eventsourcing.NewCommandBase[Member](uuid.New(), issuer),
		Name:        name,
		Email:       email,
	})
}
