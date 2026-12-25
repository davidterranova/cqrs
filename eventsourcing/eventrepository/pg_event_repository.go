package eventrepository

import (
	"context"
	"errors"
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/davidterranova/cqrs/pg"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

const (
	// uniqueViolation is the Postgres error code of a broken unique constraint.
	uniqueViolation = "23505"
	// versionConstraint keeps one event per version of an aggregate, see the library migrations.
	versionConstraint = "events_aggregate_version_key"
)

type pgEventRepository struct {
	db     *gorm.DB
	schema string
}

// NewPGEventRepository returns a repository that reads and writes the tables of the given schema,
// whatever the search_path of the connection. An empty schema means pg.DefaultSchema.
// It returns an error wrapping pg.ErrInvalidSchemaName for a name that pg.ResolveSchema rejects.
func NewPGEventRepository(db *gorm.DB, schema string) (*pgEventRepository, error) {
	schema, err := pg.ResolveSchema(schema)
	if err != nil {
		return nil, err
	}

	return &pgEventRepository{
		db:     db,
		schema: schema,
	}, nil
}

// inSchema runs fn in a transaction whose search_path is the schema of the repository,
// so the unqualified table names resolve there. The setting lasts until the transaction ends
// and does not leak to other users of the pooled connection.
func (r pgEventRepository) inSchema(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT set_config('search_path', ?, true)", r.schema).Error; err != nil {
			return fmt.Errorf("select schema %q: %w", r.schema, err)
		}

		return fn(tx)
	})
}

func (r pgEventRepository) Save(ctx context.Context, publishOutbox bool, events ...eventsourcing.EventInternal) error {
	if len(events) == 0 {
		return nil
	}

	pgEvents := make([]*pgEvent, 0, len(events))
	outboxEntries := make([]*pgEventOutbox, 0, len(events))

	for _, event := range events {
		pgEvents = append(pgEvents, toPgEvent(event))

		outboxEntries = append(outboxEntries, &pgEventOutbox{
			EventId:          event.EventId,
			Published:        event.EventPublished,
			AggregateType:    string(event.AggregateType),
			AggregateVersion: event.AggregateVersion,
		})
	}

	return r.inSchema(ctx, func(tx *gorm.DB) error {
		err := tx.Create(pgEvents).Error
		if isVersionConflict(err) {
			return fmt.Errorf("%w: %w", eventsourcing.ErrVersionConflict, err)
		}
		if err != nil {
			return fmt.Errorf("failed to create events in event_store table: %w", err)
		}

		for _, event := range events {
			log.Debug().Str("type", event.EventType.String()).Interface("event", event).Msg("stored event")
		}

		if err := queueDeliveries(tx, events); err != nil {
			return err
		}

		if !publishOutbox {
			return nil
		}

		err = tx.Create(outboxEntries).Error
		if err != nil {
			return fmt.Errorf("failed to create events in event_outbox table: %w", err)
		}

		return nil
	})
}

func isVersionConflict(err error) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == versionConstraint
}

func (r pgEventRepository) Get(ctx context.Context, filter eventsourcing.EventQuery) ([]eventsourcing.EventInternal, error) {
	var pgEvents []pgEvent
	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		query := tx.
			Model(&pgEvent{}).
			Scopes(
				issuedByScope(filter.IssuedBy()),
				eventTypeScope(filter.EventType()),
				aggregateTypeScope(filter.AggregateType()),
				aggregateIdScope(filter.AggregateId()),
				upToVersionScope(filter.UpToVersion()),
				afterVersionScope(filter.AfterVersion()),
				publishedScope(filter.Published()),
				orderScope(filter.AggregateId()),
			)

		if filter.Limit() != nil {
			query = query.Limit(*filter.Limit())
		}
		if filter.GroupBy() != nil {
			query = query.Group(*filter.GroupBy())
		}

		return query.Find(&pgEvents).Error
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get events from event_store table: %w", err)
	}

	events, err := fromPgEventSlice(pgEvents)
	if err != nil {
		return nil, fmt.Errorf("failed to hydrate events from pgEvents: %w", err)
	}

	return events, nil
}

func (r pgEventRepository) GetUnpublished(ctx context.Context, aggregateType eventsourcing.AggregateType, batchSize int) ([]eventsourcing.EventInternal, error) {
	var unpublishedEvents []pgEvent
	err := r.inSchema(ctx, func(tx *gorm.DB) error {
		var pgOutboxEntries []uuid.UUID
		err := tx.
			Model(&pgEventOutbox{}).
			Where("published = ?", false).
			Where("aggregate_type = ?", aggregateType).
			Group("event_id").
			Order("aggregate_version ASC").
			Limit(batchSize).
			Pluck("event_id", &pgOutboxEntries).
			Error
		if err != nil {
			return fmt.Errorf("failed to load unpublished events from outbox: %w", err)
		}

		if len(pgOutboxEntries) == 0 {
			return nil
		}

		err = tx.
			Where("event_id IN ?", pgOutboxEntries).
			Order("aggregate_version, aggregate_id").
			Find(&unpublishedEvents).Error
		if err != nil {
			return fmt.Errorf("failed to load unpublished events: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if len(unpublishedEvents) == 0 {
		return nil, nil
	}

	for _, event := range unpublishedEvents {
		log.Debug().
			Str("event_type", event.EventType).
			Str("event_id", event.EventId.String()).
			Str("aggregate_type", string(event.AggregateType)).
			Str("aggregate_id", event.AggregateId.String()).
			Msg("loaded unpublished event")
	}

	return fromPgEventSlice(unpublishedEvents)
}

func (r pgEventRepository) MarkAs(ctx context.Context, asPublished bool, events ...eventsourcing.EventInternal) error {
	if len(events) == 0 {
		return nil
	}

	var eventIds []uuid.UUID
	for _, event := range events {
		eventIds = append(eventIds, event.EventId)
	}

	return r.inSchema(ctx, func(tx *gorm.DB) error {
		return tx.Model(&pgEventOutbox{}).Where("event_id IN ?", eventIds).Update("published", asPublished).Error
	})
}

// orderScope sorts the events of one aggregate by version, whatever the clocks of the writers said.
// Events of several aggregates are sorted by issue time.
func orderScope(aggregateId *uuid.UUID) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if aggregateId != nil {
			return db.Order("events.aggregate_version")
		}

		return db.Order("events.event_issued_at, events.aggregate_id, events.aggregate_version")
	}
}

func issuedByScope(user eventsourcing.User) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if user == nil {
			return db
		}

		return db.Where("events.event_issued_by = ?", user)
	}
}

func publishedScope(published *bool) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if published == nil {
			return db
		}

		// return db.InnerJoins("Outbox", db.Where(&pgEventOutbox{Published: *published})) //! according to doc, this should work but does not https://gorm.io/docs/query.html
		return db.InnerJoins("Join events_outbox Outbox ON Outbox.event_id = events.event_id WHERE Outbox.published = ?", published)
	}
}

func eventTypeScope(eventType *eventsourcing.EventType) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if eventType == nil {
			return db
		}

		return db.Where("events.event_type = ?", *eventType)
	}
}

func aggregateTypeScope(aggregateType *eventsourcing.AggregateType) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if aggregateType == nil {
			return db
		}

		return db.Where("events.aggregate_type = ?", *aggregateType)
	}
}

func aggregateIdScope(aggregateId *uuid.UUID) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if aggregateId == nil {
			return db
		}

		return db.Where("events.aggregate_id = ?", *aggregateId)
	}
}

func afterVersionScope(version *int) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if version == nil {
			return db
		}

		return db.Where("events.aggregate_version > ?", *version)
	}
}

func upToVersionScope(version *int) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if version == nil {
			return db
		}

		return db.Where("events.aggregate_version <= ?", *version)
	}
}
