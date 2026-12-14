package main

import (
	"context"
	"errors"

	"github.com/davidterranova/cqrs"
	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
)

const (
	BookAggregateType  eventsourcing.AggregateType = "book"
	EvtTypeBookCreated eventsourcing.EventType     = "book.created"
)

// Book is the first aggregate of the service
type Book struct {
	*eventsourcing.AggregateBase[Book]

	title string
}

func NewBook() *Book {
	return &Book{
		AggregateBase: eventsourcing.NewAggregateBase[Book](uuid.Nil, 0),
	}
}

func (b Book) AggregateType() eventsourcing.AggregateType {
	return BookAggregateType
}

func (b Book) Title() string {
	return b.title
}

// EvtBookCreated is emitted when a book is created
type EvtBookCreated struct {
	eventsourcing.EventBase[Book]
	Title string
}

func (e EvtBookCreated) Apply(b *Book) error {
	b.Init(e)
	b.title = e.Title

	return nil
}

func bookEvents() []cqrs.EventRegistration[Book] {
	return []cqrs.EventRegistration[Book]{
		{Type: EvtTypeBookCreated, Sample: &EvtBookCreated{}},
	}
}

// cmdCreateBook is the command to create a book
type cmdCreateBook struct {
	eventsourcing.CommandBase[Book]
	Title string
}

func (c cmdCreateBook) Apply(aggregate *Book) ([]eventsourcing.Event[Book], error) {
	return []eventsourcing.Event[Book]{&EvtBookCreated{Title: c.Title}}, nil
}

func createBook(ctx context.Context, handler eventsourcing.CommandHandler[Book], issuer eventsourcing.User, title string) (*Book, error) {
	if title == "" {
		return nil, errors.New("create book: title is required")
	}

	return handler.HandleCommand(ctx, cmdCreateBook{
		CommandBase: eventsourcing.NewCommandBase[Book](uuid.New(), issuer),
		Title:       title,
	})
}
