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

func (r pgEventRepository) Save(ctx context.Context, events ...eventsourcing.EventInternal) error {
	if len(events) == 0 {
		return nil
	}

	pgEvents := make([]*pgEvent, 0, len(events))
	for _, event := range events {
		pgEvents = append(pgEvents, toPgEvent(event))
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
			// never the data nor the claimed values: they can be personal data
			log.Debug().
				Str("type", event.EventType.String()).
				Str("aggregate_type", string(event.AggregateType)).
				Str("aggregate_id", event.AggregateId.String()).
				Int("aggregate_version", event.AggregateVersion).
				Msg("stored event")
		}

		if err := applyUniqueValues(tx, events); err != nil {
			return err
		}

		return queueDeliveries(tx, events)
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
