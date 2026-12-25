package eventrepository

import (
	"fmt"

	"github.com/davidterranova/cqrs/eventsourcing"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// claimValueQuery takes a free value and returns its holder. The no-op update locks an existing row, and waits
// for a concurrent claim of the same value to commit or roll back.
const claimValueQuery = `INSERT INTO events_unique_values (scope, value, aggregate_type, aggregate_id)
	VALUES (?, ?, ?, ?)
	ON CONFLICT (scope, value) DO UPDATE SET scope = excluded.scope
	RETURNING aggregate_type, aggregate_id`

type holder struct {
	AggregateType eventsourcing.AggregateType
	AggregateId   uuid.UUID
}

// applyUniqueValues releases and claims the values of the events, in their order.
func applyUniqueValues(tx *gorm.DB, events []eventsourcing.EventInternal) error {
	for _, event := range events {
		for _, v := range event.Releases {
			err := tx.Exec(`DELETE FROM events_unique_values
				WHERE scope = ? AND value = ? AND aggregate_type = ? AND aggregate_id = ?`,
				v.Scope, v.Value, event.AggregateType, event.AggregateId).Error
			if err != nil {
				return fmt.Errorf("release a value of scope %q: %w", v.Scope, err)
			}
		}
		for _, v := range event.Claims {
			var held holder
			err := tx.Raw(claimValueQuery, v.Scope, v.Value, event.AggregateType, event.AggregateId).Scan(&held).Error
			if err != nil {
				return fmt.Errorf("claim a value of scope %q: %w", v.Scope, err)
			}
			if held.AggregateType != event.AggregateType || held.AggregateId != event.AggregateId {
				return fmt.Errorf("%w: scope %q", eventsourcing.ErrUniqueValueTaken, v.Scope)
			}
		}
	}

	return nil
}
